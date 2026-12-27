package korvus

import (
	"context"
	"fmt"
	"os"
	"strings"

	apiextensionsclientset "k8s.io/apiextensions-api/pkg/client/clientset/clientset"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
	"github.com/dgcosenza/korvus/pkg/utils"
)

func retrieveResourceDiffs(resourceList []string, diffRetriever func(resource string) ResourceDiff) []ResourceDiff {
	return retrieveResourceDiffsWithConcurrency(context.Background(), resourceList, utils.MaxParallelWorkers(), diffRetriever)
}

func retrieveResourceDiffsWithConcurrency(ctx context.Context, resourceList []string, maxWorkers int, diffRetriever func(resource string) ResourceDiff) []ResourceDiff {
	resourceJobs := make([]func() ResourceDiff, 0, len(resourceList))
	for _, resource := range resourceList {
		resourceName := resource
		resourceJobs = append(resourceJobs, func() ResourceDiff {
			return diffRetriever(resourceName)
		})
	}

	return utils.RunJobsContext(ctx, resourceJobs, maxWorkers, resourceDiffJobPanicHandler)
}

func lookupCanonicalInMap(kinds map[string]ResourceKind, name string) (string, bool) {
	if _, exists := kinds[name]; exists {
		return name, true
	}
	for singular, resourceKind := range kinds {
		if resourceKind.Plural == name {
			return singular, true
		}
		for _, shortName := range resourceKind.ShortNames {
			if shortName == name {
				return singular, true
			}
		}
	}
	return "", false
}

func getCanonicalResourceType(resourceName string) string {
	resourceName = strings.ToLower(strings.TrimSpace(resourceName))
	if resourceName == "" {
		return ""
	}
	if canonical, ok := lookupCanonicalInMap(ResourceKindList, resourceName); ok {
		return canonical
	}
	if canonical, ok := lookupCanonicalInMap(builtinResourceKinds, resourceName); ok {
		return canonical
	}
	return resourceName
}

func isClusterScopedCanonicalType(canonicalType string) bool {
	switch canonicalType {
	case "customresourcedefinition",
		"persistentvolume",
		"clusterrole",
		"clusterrolebinding",
		"storageclass",
		"volumeattachment",
		"priorityclass":
		return true
	default:
		return false
	}
}

func isNamespacedCanonicalType(canonicalType string) bool {
	switch canonicalType {
	case "configmap",
		"service",
		"secret",
		"serviceaccount",
		"deployment",
		"statefulset",
		"role",
		"horizontalpodautoscaler",
		"persistentvolumeclaim",
		"ingress",
		"poddisruptionbudget",
		"pod",
		"job",
		"replicaset",
		"daemonset",
		"networkpolicy",
		"rolebinding":
		return true
	default:
		return false
	}
}

func retrieveNoNamespaceDiff(clientset kubernetes.Interface, apiExtClient apiextensionsclientset.Interface, dynamicClient dynamic.Interface, resourceList []string, filterOpts *filters.Options, opts common.Opts) ([]ResourceDiff, []string) {
	var noNamespaceJobs []func() ResourceDiff
	markedForRemoval := make([]bool, len(resourceList))

	for counter, resource := range resourceList {
		canonicalType := getCanonicalResourceType(resource)
		switch canonicalType {
		case "customresourcedefinition":
			noNamespaceJobs = append(noNamespaceJobs, func() ResourceDiff {
				return getUnusedCrds(apiExtClient, dynamicClient, filterOpts)
			})
			markedForRemoval[counter] = true
		case "persistentvolume":
			noNamespaceJobs = append(noNamespaceJobs, func() ResourceDiff {
				return getUnusedPvs(clientset, filterOpts)
			})
			markedForRemoval[counter] = true
		case "clusterrole":
			noNamespaceJobs = append(noNamespaceJobs, func() ResourceDiff {
				return getUnusedClusterRoles(clientset, filterOpts)
			})
			markedForRemoval[counter] = true
		case "clusterrolebinding":
			noNamespaceJobs = append(noNamespaceJobs, func() ResourceDiff {
				return getUnusedClusterRoleBindings(clientset, filterOpts, opts)
			})
			markedForRemoval[counter] = true
		case "storageclass":
			noNamespaceJobs = append(noNamespaceJobs, func() ResourceDiff {
				return getUnusedStorageClasses(clientset, filterOpts)
			})
			markedForRemoval[counter] = true
		case "volumeattachment":
			noNamespaceJobs = append(noNamespaceJobs, func() ResourceDiff {
				return getUnusedVolumeAttachments(clientset, filterOpts)
			})
			markedForRemoval[counter] = true
		case "priorityclass":
			noNamespaceJobs = append(noNamespaceJobs, func() ResourceDiff {
				return getUnusedPriorityClasses(clientset, filterOpts)
			})
			markedForRemoval[counter] = true
		}
	}

	noNamespaceDiff := utils.RunJobsContext(filterOpts.RequestContext(), noNamespaceJobs, utils.ResolveConcurrency(opts.Concurrency), resourceDiffJobPanicHandler)

	var clearedResourceList []string
	for i, marked := range markedForRemoval {
		if !marked {
			clearedResourceList = append(clearedResourceList, resourceList[i])
		}
	}

	return noNamespaceDiff, clearedResourceList
}

func collectSingleNamespaceResourceDiff(
	clientset kubernetes.Interface,
	namespace string,
	canonicalType string,
	pvSecrets func() (map[string][]string, error),
	clusterRoleNames func() (sets.Set[string], error),
	filterOpts *filters.Options,
	opts common.Opts,
) ResourceDiff {
	switch canonicalType {
	case "configmap":
		return getUnusedCMs(clientset, namespace, filterOpts, opts)
	case "service":
		return getUnusedSVCs(clientset, namespace, filterOpts, opts)
	case "secret":
		return getUnusedSecrets(clientset, namespace, pvSecrets, filterOpts, opts)
	case "serviceaccount":
		return getUnusedServiceAccounts(clientset, namespace, filterOpts, opts)
	case "deployment":
		return getUnusedDeployments(clientset, namespace, filterOpts, opts)
	case "statefulset":
		return getUnusedStatefulSets(clientset, namespace, filterOpts, opts)
	case "role":
		return getUnusedRoles(clientset, namespace, filterOpts, opts)
	case "horizontalpodautoscaler":
		return getUnusedHpas(clientset, namespace, filterOpts, opts)
	case "persistentvolumeclaim":
		return getUnusedPvcs(clientset, namespace, filterOpts, opts)
	case "ingress":
		return getUnusedIngresses(clientset, namespace, filterOpts, opts)
	case "poddisruptionbudget":
		return getUnusedPdbs(clientset, namespace, filterOpts, opts)
	case "pod":
		return getUnusedPods(clientset, namespace, filterOpts, opts)
	case "job":
		return getUnusedJobs(clientset, namespace, filterOpts, opts)
	case "replicaset":
		return getUnusedReplicaSets(clientset, namespace, filterOpts, opts)
	case "daemonset":
		return getUnusedDaemonSets(clientset, namespace, filterOpts, opts)
	case "networkpolicy":
		return getUnusedNetworkPolicies(clientset, namespace, filterOpts, opts)
	case "rolebinding":
		return getUnusedRoleBindings(clientset, namespace, clusterRoleNames, filterOpts, opts)
	default:
		return ResourceDiff{}
	}
}

func retrieveNamespaceDiffs(clientset kubernetes.Interface, namespace string, resourceList []string, pvSecrets func() (map[string][]string, error), clusterRoleNames func() (sets.Set[string], error), filterOpts *filters.Options, opts common.Opts) []ResourceDiff {
	return retrieveResourceDiffsWithConcurrency(filterOpts.RequestContext(), resourceList, utils.ResolveConcurrency(opts.Concurrency), func(resource string) ResourceDiff {
		canonicalType := getCanonicalResourceType(resource)
		if !isNamespacedCanonicalType(canonicalType) {
			fmt.Fprintf(os.Stderr, "resource type %q is not supported\n", resource)
			return ResourceDiff{}
		}
		return collectSingleNamespaceResourceDiff(clientset, namespace, canonicalType, pvSecrets, clusterRoleNames, filterOpts, opts)
	})
}

// deleteResourceType maps the type name used in the results (for example "Pvc")
// to the key DeleteResource knows (for example "PVC"). It reports false for
// types that cannot be deleted, such as "Crd".
func deleteResourceType(ctx context.Context, resourceType string) (string, bool) {
	for deletable := range DeleteResourceCmd(ctx) {
		if strings.EqualFold(deletable, resourceType) {
			return deletable, true
		}
	}
	return resourceType, false
}

// uniqueResourceKinds trims whitespace, ignores empty entries, and drops repeated kinds
// naming the same canonical resource (for example "cm, configmaps").
func uniqueResourceKinds(resourceList []string) []string {
	seen := make(map[string]bool, len(resourceList))
	unique := make([]string, 0, len(resourceList))
	for _, raw := range resourceList {
		resource := strings.TrimSpace(raw)
		if resource == "" {
			continue
		}
		canonicalType := getCanonicalResourceType(resource)
		if seen[canonicalType] {
			continue
		}
		seen[canonicalType] = true
		unique = append(unique, resource)
	}
	return unique
}

func collectUnusedMulti(
	resourceNames string,
	filterOpts *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	opts common.Opts,
) (map[string]map[string][]ResourceInfo, error) {
	rawList := strings.Split(resourceNames, ",")
	resourceList := uniqueResourceKinds(rawList)
	if len(resourceList) == 0 {
		return nil, fmt.Errorf("at least one resource type must be specified")
	}

	var (
		clusterResources    []string
		namespacedResources []string
		unsupported         []string
	)

	for _, res := range resourceList {
		canonical := getCanonicalResourceType(res)
		switch {
		case isClusterScopedCanonicalType(canonical):
			clusterResources = append(clusterResources, canonical)
		case isNamespacedCanonicalType(canonical):
			namespacedResources = append(namespacedResources, canonical)
		default:
			unsupported = append(unsupported, res)
		}
	}

	if len(unsupported) > 0 {
		return nil, fmt.Errorf("unsupported resource type(s): %s", strings.Join(unsupported, ", "))
	}

	scanOpts, _ := withScanCache(filterOpts)
	ctx := scanOpts.RequestContext()
	concurrency := utils.ResolveConcurrency(opts.Concurrency)

	collectOpts := opts
	collectOpts.DeleteFlag = false

	var namespaces []string
	if len(namespacedResources) > 0 {
		var err error
		namespaces, err = scanOpts.ResolveNamespaces(clientset)
		if err != nil {
			return nil, err
		}
	}

	var jobs []func() scopedResourceDiff

	for _, canonical := range clusterResources {
		resType := canonical
		switch resType {
		case "customresourcedefinition":
			jobs = append(jobs, func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedCrds(apiExtClient, dynamicClient, scanOpts)}
			})
		case "persistentvolume":
			jobs = append(jobs, func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedPvs(clientset, scanOpts)}
			})
		case "clusterrole":
			jobs = append(jobs, func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedClusterRoles(clientset, scanOpts)}
			})
		case "clusterrolebinding":
			jobs = append(jobs, func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedClusterRoleBindings(clientset, scanOpts, collectOpts)}
			})
		case "storageclass":
			jobs = append(jobs, func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedStorageClasses(clientset, scanOpts)}
			})
		case "volumeattachment":
			jobs = append(jobs, func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedVolumeAttachments(clientset, scanOpts)}
			})
		case "priorityclass":
			jobs = append(jobs, func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedPriorityClasses(clientset, scanOpts)}
			})
		}
	}

	if len(namespacedResources) > 0 {
		pvSecrets := persistentVolumeSecretsOnce(ctx, clientset)
		clusterRoleNames := existingClusterRoleNamesOnce(ctx, clientset)
		for _, namespace := range namespaces {
			ns := namespace
			for _, canonical := range namespacedResources {
				resType := canonical
				jobs = append(jobs, func() scopedResourceDiff {
					return scopedResourceDiff{
						namespace: ns,
						diff:      collectSingleNamespaceResourceDiff(clientset, ns, resType, pvSecrets, clusterRoleNames, scanOpts, collectOpts),
					}
				})
			}
		}
	}

	results := utils.RunJobsContext(ctx, jobs, concurrency, resourceDiffJobPanicHandler)
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		for i := range results {
			if len(results[i].diff.diff) == 0 {
				continue
			}
			deleteType, deletable := deleteResourceType(ctx, results[i].diff.resourceType)
			if !deletable {
				fmt.Fprintf(os.Stderr, "Deleting %s is not supported, leaving the entries as reported\n", results[i].diff.resourceType)
				continue
			}
			updated, err := DeleteResourceWithOptions(ctx, results[i].diff.diff, clientset, results[i].namespace, deleteType, delOpts)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Failed to delete %s in namespace %q: %v\n", results[i].diff.resourceType, results[i].namespace, err)
				continue
			}
			results[i].diff.diff = updated
		}
	}

	resources := make(map[string]map[string][]ResourceInfo)
	groupBy := opts.GroupBy
	if groupBy == "" {
		groupBy = "namespace"
	}

	if groupBy == "namespace" {
		if len(clusterResources) > 0 {
			resources[""] = make(map[string][]ResourceInfo)
		}
		for _, ns := range namespaces {
			resources[ns] = make(map[string][]ResourceInfo)
		}
		for _, res := range results {
			if res.diff.resourceType == "" {
				continue
			}
			if res.namespace == "" && len(res.diff.diff) == 0 {
				continue
			}
			if _, ok := resources[res.namespace]; !ok {
				resources[res.namespace] = make(map[string][]ResourceInfo)
			}
			resources[res.namespace][res.diff.resourceType] = res.diff.diff
		}
		if len(clusterResources) > 0 && len(resources[""]) == 0 {
			delete(resources, "")
		}
	} else {
		for _, res := range results {
			if res.diff.resourceType == "" {
				continue
			}
			appendResources(resources, res.diff.resourceType, res.namespace, res.diff.diff)
		}
	}

	return resources, nil
}

func GetUnusedMulti(resourceNames string, filterOpts *filters.Options, clientset kubernetes.Interface, apiExtClient apiextensionsclientset.Interface, dynamicClient dynamic.Interface, outputFormat string, opts common.Opts) (string, error) {
	resources, err := collectUnusedMulti(resourceNames, filterOpts, clientset, apiExtClient, dynamicClient, opts)
	if err != nil {
		return "", err
	}
	return formatUnusedResources(filterOpts.RequestContext(), resources, outputFormat, opts)
}
