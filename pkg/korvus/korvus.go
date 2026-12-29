package korvus

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	apiextensionsclientset "k8s.io/apiextensions-api/pkg/client/clientset/clientset"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"
)

const (
	// DefaultKubeQPS is the default client-side rate limit for Kubernetes API requests.
	DefaultKubeQPS float32 = 50
	// DefaultKubeBurst is the default client-side burst limit for Kubernetes API requests.
	DefaultKubeBurst int = 100
	// DefaultKubeClientTimeout bounds Kubernetes API HTTP requests (including discovery calls
	// that do not accept a context.Context) when no explicit timeout is configured.
	DefaultKubeClientTimeout = 30 * time.Second
)

var ResourceKindList map[string]ResourceKind

// builtinResourceKinds provides fallback canonical/plural/short-name mappings
// even when API discovery has not been run or lacks permissions.
var builtinResourceKinds = map[string]ResourceKind{
	"configmap":                {Plural: "configmaps", ShortNames: []string{"cm"}},
	"secret":                   {Plural: "secrets"},
	"service":                  {Plural: "services", ShortNames: []string{"svc"}},
	"serviceaccount":           {Plural: "serviceaccounts", ShortNames: []string{"sa"}},
	"deployment":               {Plural: "deployments", ShortNames: []string{"deploy"}},
	"statefulset":              {Plural: "statefulsets", ShortNames: []string{"sts"}},
	"daemonset":                {Plural: "daemonsets", ShortNames: []string{"ds"}},
	"replicaset":               {Plural: "replicasets", ShortNames: []string{"rs"}},
	"pod":                      {Plural: "pods", ShortNames: []string{"po"}},
	"job":                      {Plural: "jobs"},
	"ingress":                  {Plural: "ingresses", ShortNames: []string{"ing"}},
	"networkpolicy":            {Plural: "networkpolicies", ShortNames: []string{"netpol"}},
	"horizontalpodautoscaler":  {Plural: "horizontalpodautoscalers", ShortNames: []string{"hpa"}},
	"poddisruptionbudget":      {Plural: "poddisruptionbudgets", ShortNames: []string{"pdb"}},
	"persistentvolumeclaim":    {Plural: "persistentvolumeclaims", ShortNames: []string{"pvc"}},
	"persistentvolume":         {Plural: "persistentvolumes", ShortNames: []string{"pv"}},
	"customresourcedefinition": {Plural: "customresourcedefinitions", ShortNames: []string{"crd"}},
	"role":                     {Plural: "roles"},
	"rolebinding":              {Plural: "rolebindings", ShortNames: []string{"rb"}},
	"clusterrole":              {Plural: "clusterroles", ShortNames: []string{"cr"}},
	"clusterrolebinding":       {Plural: "clusterrolebindings", ShortNames: []string{"crb"}},
	"storageclass":             {Plural: "storageclasses", ShortNames: []string{"sc"}},
	"volumeattachment":         {Plural: "volumeattachments", ShortNames: []string{"va"}},
	"priorityclass":            {Plural: "priorityclasses", ShortNames: []string{"pc"}},
}

type ExceptionResource struct {
	Namespace    string
	ResourceName string
	MatchRegex   bool
}

type ResourceKind struct {
	Plural     string
	ShortNames []string
}

// ClientOptions controls Kubernetes REST client construction and rate limiting.
type ClientOptions struct {
	Kubeconfig string
	QPS        float32
	Burst      int
	Timeout    time.Duration
}

// Clients bundles Kubernetes clients initialized from a single shared rest.Config.
type Clients struct {
	Config        *rest.Config
	Clientset     *kubernetes.Clientset
	APIExtClient  *apiextensionsclientset.Clientset
	DynamicClient *dynamic.DynamicClient
}

type Config struct {
	ExceptionClusterRoles        []ExceptionResource `json:"exceptionClusterRoles"`
	ExceptionClusterRoleBindings []ExceptionResource `json:"exceptionClusterRoleBindings"`
	ExceptionConfigMaps          []ExceptionResource `json:"exceptionConfigMaps"`
	ExceptionCrds                []ExceptionResource `json:"exceptionCrds"`
	ExceptionDaemonSets          []ExceptionResource `json:"exceptionDaemonSets"`
	ExceptionDeployments         []ExceptionResource `json:"exceptionDeployments"`
	ExceptionRoles               []ExceptionResource `json:"exceptionRoles"`
	ExceptionSecrets             []ExceptionResource `json:"exceptionSecrets"`
	ExceptionServiceAccounts     []ExceptionResource `json:"exceptionServiceAccounts"`
	ExceptionServices            []ExceptionResource `json:"exceptionServices"`
	ExceptionStatefulSets        []ExceptionResource `json:"exceptionStatefulSets"`
	ExceptionStorageClasses      []ExceptionResource `json:"exceptionStorageClasses"`
	ExceptionJobs                []ExceptionResource `json:"exceptionJobs"`
	ExceptionPdbs                []ExceptionResource `json:"exceptionPdbs"`
	ExceptionRoleBindings        []ExceptionResource `json:"exceptionRoleBindings"`
	ExceptionPriorityClasses     []ExceptionResource `json:"exceptionPriorityClasses"`
}

type exactExceptionKey struct {
	namespace    string
	resourceName string
}

type regexExceptionRule struct {
	namespaceRe *regexp.Regexp
	nameRe      *regexp.Regexp
}

type compiledExceptions struct {
	exact map[exactExceptionKey]struct{}
	regex []regexExceptionRule
}

func compileExceptions(exceptions []ExceptionResource) (*compiledExceptions, error) {
	compiled := &compiledExceptions{
		exact: make(map[exactExceptionKey]struct{}, len(exceptions)),
	}
	for _, e := range exceptions {
		if e.MatchRegex {
			nsRe, err := regexp.Compile(e.Namespace)
			if err != nil {
				return nil, fmt.Errorf("invalid exception namespace regex %q: %w", e.Namespace, err)
			}
			nameRe, err := regexp.Compile(e.ResourceName)
			if err != nil {
				return nil, fmt.Errorf("invalid exception resource regex %q: %w", e.ResourceName, err)
			}
			compiled.regex = append(compiled.regex, regexExceptionRule{
				namespaceRe: nsRe,
				nameRe:      nameRe,
			})
			continue
		}
		compiled.exact[exactExceptionKey{
			namespace:    e.Namespace,
			resourceName: e.ResourceName,
		}] = struct{}{}
	}
	return compiled, nil
}

func (c *compiledExceptions) Match(resourceName, namespace string) bool {
	if c == nil {
		return false
	}
	if _, ok := c.exact[exactExceptionKey{namespace: namespace, resourceName: resourceName}]; ok {
		return true
	}
	for _, rule := range c.regex {
		if rule.nameRe.MatchString(resourceName) && rule.namespaceRe.MatchString(namespace) {
			return true
		}
	}
	return false
}

type builtinExceptions struct {
	ClusterRoles        *compiledExceptions
	ClusterRoleBindings *compiledExceptions
	ConfigMaps          *compiledExceptions
	Crds                *compiledExceptions
	DaemonSets          *compiledExceptions
	Deployments         *compiledExceptions
	Jobs                *compiledExceptions
	Pdbs                *compiledExceptions
	PriorityClasses     *compiledExceptions
	RoleBindings        *compiledExceptions
	Roles               *compiledExceptions
	Secrets             *compiledExceptions
	ServiceAccounts     *compiledExceptions
	Services            *compiledExceptions
	StatefulSets        *compiledExceptions
	StorageClasses      *compiledExceptions
}

var loadBuiltinExceptions = sync.OnceValues(func() (*builtinExceptions, error) {
	compileFromBytes := func(data []byte, selector func(*Config) []ExceptionResource) (*compiledExceptions, error) {
		cfg, err := unmarshalConfig(data)
		if err != nil {
			return nil, err
		}
		return compileExceptions(selector(cfg))
	}

	b := &builtinExceptions{}
	var err error
	if b.ClusterRoles, err = compileFromBytes(clusterRolesConfig, func(c *Config) []ExceptionResource { return c.ExceptionClusterRoles }); err != nil {
		return nil, err
	}
	if b.ClusterRoleBindings, err = compileFromBytes(clusterRoleBindingsConfig, func(c *Config) []ExceptionResource { return c.ExceptionClusterRoleBindings }); err != nil {
		return nil, err
	}
	if b.ConfigMaps, err = compileFromBytes(configMapsConfig, func(c *Config) []ExceptionResource { return c.ExceptionConfigMaps }); err != nil {
		return nil, err
	}
	if b.Crds, err = compileFromBytes(crdsConfig, func(c *Config) []ExceptionResource { return c.ExceptionCrds }); err != nil {
		return nil, err
	}
	if b.DaemonSets, err = compileFromBytes(daemonsetsConfig, func(c *Config) []ExceptionResource { return c.ExceptionDaemonSets }); err != nil {
		return nil, err
	}
	if b.Deployments, err = compileFromBytes(deploymentsConfig, func(c *Config) []ExceptionResource { return c.ExceptionDeployments }); err != nil {
		return nil, err
	}
	if b.Jobs, err = compileFromBytes(jobsConfig, func(c *Config) []ExceptionResource { return c.ExceptionJobs }); err != nil {
		return nil, err
	}
	if b.Pdbs, err = compileFromBytes(pdbsConfig, func(c *Config) []ExceptionResource { return c.ExceptionPdbs }); err != nil {
		return nil, err
	}
	if b.PriorityClasses, err = compileFromBytes(priorityClassesConfig, func(c *Config) []ExceptionResource { return c.ExceptionPriorityClasses }); err != nil {
		return nil, err
	}
	if b.RoleBindings, err = compileFromBytes(roleBindingsConfig, func(c *Config) []ExceptionResource { return c.ExceptionRoleBindings }); err != nil {
		return nil, err
	}
	if b.Roles, err = compileFromBytes(rolesConfig, func(c *Config) []ExceptionResource { return c.ExceptionRoles }); err != nil {
		return nil, err
	}
	if b.Secrets, err = compileFromBytes(secretsConfig, func(c *Config) []ExceptionResource { return c.ExceptionSecrets }); err != nil {
		return nil, err
	}
	if b.ServiceAccounts, err = compileFromBytes(serviceAccountsConfig, func(c *Config) []ExceptionResource { return c.ExceptionServiceAccounts }); err != nil {
		return nil, err
	}
	if b.Services, err = compileFromBytes(servicesConfig, func(c *Config) []ExceptionResource { return c.ExceptionServices }); err != nil {
		return nil, err
	}
	if b.StatefulSets, err = compileFromBytes(statefulsetConfig, func(c *Config) []ExceptionResource { return c.ExceptionStatefulSets }); err != nil {
		return nil, err
	}
	if b.StorageClasses, err = compileFromBytes(storageClassesConfig, func(c *Config) []ExceptionResource { return c.ExceptionStorageClasses }); err != nil {
		return nil, err
	}

	return b, nil
})

func RemoveDuplicatesAndSort(slice []string) []string {
	uniqueSet := make(map[string]struct{}, len(slice))
	for _, item := range slice {
		uniqueSet[item] = struct{}{}
	}
	uniqueSlice := make([]string, 0, len(uniqueSet))
	for item := range uniqueSet {
		uniqueSlice = append(uniqueSlice, item)
	}
	sort.Strings(uniqueSlice)
	return uniqueSlice
}

func GetKubeConfigPath() string {
	home := homedir.HomeDir()
	return filepath.Join(home, ".kube", "config")
}

func isRunningInCluster() bool {
	_, err := os.Stat("/var/run/secrets/kubernetes.io/serviceaccount/token")
	return err == nil
}

func GetClusterName(kubeconfig string) string {
	if isRunningInCluster() {
		return ""
	}

	loader := clientcmd.NewDefaultClientConfigLoadingRules()
	loader.ExplicitPath = kubeconfig
	overrides := &clientcmd.ConfigOverrides{}
	config := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loader, overrides)
	rawConfig, err := config.RawConfig()
	if err != nil {
		return ""
	}

	contexts, ok := rawConfig.Contexts[rawConfig.CurrentContext]
	if !ok || contexts.Cluster == "" {
		return ""
	}

	return contexts.Cluster
}

func GetConfig(kubeconfig string) (*rest.Config, error) {
	return GetConfigWithOptions(ClientOptions{Kubeconfig: kubeconfig})
}

func GetConfigWithOptions(opts ClientOptions) (*rest.Config, error) {
	var (
		cfg *rest.Config
		err error
	)

	if opts.Kubeconfig == "" && isRunningInCluster() {
		cfg, err = rest.InClusterConfig()
	} else {
		loadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
		if opts.Kubeconfig != "" {
			loadingRules.ExplicitPath = opts.Kubeconfig
		}
		configOverrides := &clientcmd.ConfigOverrides{}
		kubeConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loadingRules, configOverrides)
		cfg, err = kubeConfig.ClientConfig()
	}
	if err != nil {
		return nil, err
	}

	if opts.QPS > 0 {
		cfg.QPS = opts.QPS
	} else if cfg.QPS == 0 {
		cfg.QPS = DefaultKubeQPS
	}
	if opts.Burst > 0 {
		cfg.Burst = opts.Burst
	} else if cfg.Burst == 0 {
		cfg.Burst = DefaultKubeBurst
	}
	if opts.Timeout > 0 {
		cfg.Timeout = opts.Timeout
	} else if cfg.Timeout == 0 {
		cfg.Timeout = DefaultKubeClientTimeout
	}

	return cfg, nil
}

// NewClients builds one tuned rest.Config and initializes all Kubernetes client interfaces from it.
func NewClients(opts ClientOptions) (*Clients, error) {
	cfg, err := GetConfigWithOptions(opts)
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create Kubernetes clientset: %w", err)
	}

	apiExtClient, err := apiextensionsclientset.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create API extensions client: %w", err)
	}

	dynamicClient, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("failed to create dynamic client: %w", err)
	}

	return &Clients{
		Config:        cfg,
		Clientset:     clientset,
		APIExtClient:  apiExtClient,
		DynamicClient: dynamicClient,
	}, nil
}

func GetKubeClient(kubeconfig string) (*kubernetes.Clientset, error) {
	config, err := GetConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create Kubernetes client: %w", err)
	}
	return clientset, nil
}

func GetAPIExtensionsClient(kubeconfig string) (*apiextensionsclientset.Clientset, error) {
	config, err := GetConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
	}

	clientset, err := apiextensionsclientset.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create API extensions client: %w", err)
	}
	return clientset, nil
}

func GetDynamicClient(kubeconfig string) (*dynamic.DynamicClient, error) {
	config, err := GetConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
	}

	clientset, err := dynamic.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create dynamic client: %w", err)
	}
	return clientset, nil
}

// CalculateResourceDifference returns elements present in allResourceNames but absent from usedResourceNames in O(N+M) time.
func CalculateResourceDifference(usedResourceNames []string, allResourceNames []string) []string {
	usedSet := make(map[string]struct{}, len(usedResourceNames))
	for _, usedName := range usedResourceNames {
		usedSet[usedName] = struct{}{}
	}

	var difference []string
	for _, name := range allResourceNames {
		if _, found := usedSet[name]; !found {
			difference = append(difference, name)
		}
	}
	return difference
}

func isResourceException(resourceName, namespace string, exceptions []ExceptionResource) (bool, error) {
	compiled, err := compileExceptions(exceptions)
	if err != nil {
		return false, err
	}
	return compiled.Match(resourceName, namespace), nil
}

func unmarshalConfig(data []byte) (*Config, error) {
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		return nil, err
	}
	return &config, nil
}

func resourceInfoContains(slice []ResourceInfo, item string) bool {
	for _, element := range slice {
		if element.Name == item {
			return true
		}
	}
	return false
}

func GetResourceKinds(clientset kubernetes.Interface) (map[string]ResourceKind, error) {
	resourceTypes, err := clientset.Discovery().ServerPreferredResources()
	if err != nil {
		return nil, fmt.Errorf("error fetching server resources: %w", err)
	}

	kinds := make(map[string]ResourceKind)

	for _, list := range resourceTypes {
		if list == nil {
			continue
		}

		for _, resource := range list.APIResources {
			singularName := resource.SingularName
			if singularName == "" {
				singularName = resource.Name
			}

			resourceKind := ResourceKind{
				Plural:     resource.Name,
				ShortNames: resource.ShortNames,
			}

			kinds[singularName] = resourceKind
		}
	}

	return kinds, nil
}

func resourcePluralName(resource string) string {
	lower := strings.ToLower(strings.TrimSpace(resource))
	if lower == "" {
		return ""
	}
	if rk, ok := ResourceKindList[lower]; ok && rk.Plural != "" {
		return rk.Plural
	}
	canonical := getCanonicalResourceType(lower)
	if rk, ok := ResourceKindList[canonical]; ok && rk.Plural != "" {
		return rk.Plural
	}
	if rk, ok := builtinResourceKinds[canonical]; ok && rk.Plural != "" {
		return rk.Plural
	}
	if rk, ok := builtinResourceKinds[lower]; ok && rk.Plural != "" {
		return rk.Plural
	}
	return lower
}

// isMissing reports whether a lookup error proves the object is gone. Only NotFound does;
// callers treat any other error (such as Forbidden or timeouts) as the object being present.
func isMissing(err error) bool {
	return apierrors.IsNotFound(err)
}
