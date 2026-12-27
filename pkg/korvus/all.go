package korvus

import (
	"fmt"
	"os"
	"sync"

	apiextensionsclientset "k8s.io/apiextensions-api/pkg/client/clientset/clientset"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
	"github.com/dgcosenza/korvus/pkg/utils"
)

var (
	namespacedFlagMu   sync.RWMutex
	NamespacedFlagUsed bool
)

type ResourceDiff struct {
	resourceType string
	diff         []ResourceInfo
}

type scopedResourceDiff struct {
	namespace string
	diff      ResourceDiff
}

func resourceDiffJobPanicHandler(recovered any) {
	fmt.Fprintf(os.Stderr, "Failed to process resource diff job: %v\n", recovered)
}

func getUnusedCMs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	cmDiff, err := processNamespaceCM(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "configmaps", namespace, err)
	}
	return ResourceDiff{resourceType: "ConfigMap", diff: cmDiff}
}

func getUnusedSVCs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	svcDiff, err := processNamespaceServices(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "services", namespace, err)
	}
	return ResourceDiff{resourceType: "Service", diff: svcDiff}
}

func getUnusedSecrets(clientset kubernetes.Interface, namespace string, pvSecrets func() (map[string][]string, error), filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	var secretDiff []ResourceInfo
	refs, err := pvSecrets()
	if err == nil {
		secretDiff, err = processNamespaceSecret(clientset, namespace, refs[namespace], filterOpts, opts)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "secrets", namespace, err)
	}
	return ResourceDiff{resourceType: "Secret", diff: secretDiff}
}

func getUnusedServiceAccounts(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	saDiff, err := processNamespaceSA(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "serviceaccounts", namespace, err)
	}
	return ResourceDiff{resourceType: "ServiceAccount", diff: saDiff}
}

func getUnusedDeployments(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	deployDiff, err := processNamespaceDeployments(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "deployments", namespace, err)
	}
	return ResourceDiff{resourceType: "Deployment", diff: deployDiff}
}

func getUnusedStatefulSets(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	stsDiff, err := processNamespaceStatefulSets(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "statefulSets", namespace, err)
	}
	return ResourceDiff{resourceType: "StatefulSet", diff: stsDiff}
}

func getUnusedRoles(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	roleDiff, err := processNamespaceRoles(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "roles", namespace, err)
	}
	return ResourceDiff{resourceType: "Role", diff: roleDiff}
}

func getUnusedClusterRoles(clientset kubernetes.Interface, filterOpts *filters.Options) ResourceDiff {
	clusterRoleDiff, err := processClusterRoles(clientset, filterOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s: %v\n", "clusterRoles", err)
	}
	return ResourceDiff{resourceType: "ClusterRole", diff: clusterRoleDiff}
}

func getUnusedClusterRoleBindings(clientset kubernetes.Interface, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	clusterRoleBindingDiff, err := processClusterRoleBindings(clientset, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s: %v\n", "clusterRoleBindings", err)
	}
	return ResourceDiff{resourceType: "ClusterRoleBinding", diff: clusterRoleBindingDiff}
}

func getUnusedHpas(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	hpaDiff, err := processNamespaceHpas(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "hpas", namespace, err)
	}
	return ResourceDiff{resourceType: "Hpa", diff: hpaDiff}
}

func getUnusedPvcs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	pvcDiff, err := processNamespacePvcs(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "pvcs", namespace, err)
	}
	return ResourceDiff{resourceType: "Pvc", diff: pvcDiff}
}

func getUnusedIngresses(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	ingressDiff, err := processNamespaceIngresses(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "ingresses", namespace, err)
	}
	return ResourceDiff{resourceType: "Ingress", diff: ingressDiff}
}

func getUnusedPdbs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	pdbDiff, err := processNamespacePdbs(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "pdbs", namespace, err)
	}
	return ResourceDiff{resourceType: "Pdb", diff: pdbDiff}
}

func getUnusedCrds(apiExtClient apiextensionsclientset.Interface, dynamicClient dynamic.Interface, filterOpts *filters.Options) ResourceDiff {
	if apiExtClient == nil || dynamicClient == nil {
		return ResourceDiff{resourceType: "Crd"}
	}
	crdDiff, err := processCrds(apiExtClient, dynamicClient, filterOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s: %v\n", "Crds", err)
	}
	return ResourceDiff{resourceType: "Crd", diff: crdDiff}
}

func getUnusedPvs(clientset kubernetes.Interface, filterOpts *filters.Options) ResourceDiff {
	pvDiff, err := processPvs(clientset, filterOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s: %v\n", "Pvs", err)
	}
	return ResourceDiff{resourceType: "Pv", diff: pvDiff}
}

func getUnusedPods(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	podDiff, err := processNamespacePods(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "pods", namespace, err)
	}
	return ResourceDiff{resourceType: "Pod", diff: podDiff}
}

func getUnusedJobs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	jobDiff, err := processNamespaceJobs(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "jobs", namespace, err)
	}
	return ResourceDiff{resourceType: "Job", diff: jobDiff}
}

func getUnusedReplicaSets(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	replicaSetDiff, err := processNamespaceReplicaSets(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "ReplicaSets", namespace, err)
	}
	return ResourceDiff{resourceType: "ReplicaSet", diff: replicaSetDiff}
}

func getUnusedDaemonSets(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	dsDiff, err := processNamespaceDaemonSets(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "DaemonSets", namespace, err)
	}
	return ResourceDiff{resourceType: "DaemonSet", diff: dsDiff}
}

func getUnusedStorageClasses(clientset kubernetes.Interface, filterOpts *filters.Options) ResourceDiff {
	scDiff, err := processStorageClasses(clientset, filterOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s: %v\n", "StorageClasses", err)
	}
	return ResourceDiff{resourceType: "StorageClass", diff: scDiff}
}

func getUnusedVolumeAttachments(clientset kubernetes.Interface, filterOpts *filters.Options) ResourceDiff {
	vattsDiff, err := processVolumeAttachments(clientset, filterOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s: %v\n", "VolumeAttachments", err)
	}
	return ResourceDiff{resourceType: "VolumeAttachment", diff: vattsDiff}
}

func getUnusedPriorityClasses(clientset kubernetes.Interface, filterOpts *filters.Options) ResourceDiff {
	pcDiff, err := processPriorityClasses(clientset, filterOpts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s: %v\n", "PriorityClasses", err)
	}
	return ResourceDiff{resourceType: "PriorityClass", diff: pcDiff}
}

func getUnusedNetworkPolicies(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	netpolDiff, err := processNamespaceNetworkPolicies(clientset, namespace, filterOpts, opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "NetworkPolicies", namespace, err)
	}
	return ResourceDiff{resourceType: "NetworkPolicy", diff: netpolDiff}
}

func getUnusedRoleBindings(clientset kubernetes.Interface, namespace string, clusterRoleNames func() (sets.Set[string], error), filterOpts *filters.Options, opts common.Opts) ResourceDiff {
	var roleBindingDiff []ResourceInfo
	names, err := clusterRoleNames()
	if err == nil {
		roleBindingDiff, err = processNamespaceRoleBindings(clientset, namespace, names, filterOpts, opts)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to get %s namespace %s: %v\n", "RoleBindings", namespace, err)
	}
	return ResourceDiff{resourceType: "RoleBinding", diff: roleBindingDiff}
}

func collectUnusedAllWithScope(
	filterOpts *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	opts common.Opts,
	includeNamespaced bool,
	includeNonNamespaced bool,
) (map[string]map[string][]ResourceInfo, error) {
	scanOpts, _ := withScanCache(filterOpts)
	ctx := scanOpts.RequestContext()
	concurrency := utils.ResolveConcurrency(opts.Concurrency)

	// Always disable deletion during parallel collection so interactive prompts
	// and mutating API calls run sequentially afterwards with no stdin race.
	collectOpts := opts
	collectOpts.DeleteFlag = false

	var namespaces []string
	if includeNamespaced {
		var err error
		namespaces, err = scanOpts.ResolveNamespaces(clientset)
		if err != nil {
			return nil, err
		}
	}

	var jobs []func() scopedResourceDiff

	if includeNamespaced {
		pvSecrets := persistentVolumeSecretsOnce(ctx, clientset)
		clusterRoleNames := existingClusterRoleNamesOnce(ctx, clientset)

		for _, namespace := range namespaces {
			ns := namespace
			jobs = append(jobs,
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedCMs(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedSVCs(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedSecrets(clientset, ns, pvSecrets, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedServiceAccounts(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedDeployments(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedStatefulSets(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedRoles(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedHpas(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedPvcs(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedPods(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedIngresses(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedPdbs(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedJobs(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedReplicaSets(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedDaemonSets(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedNetworkPolicies(clientset, ns, scanOpts, collectOpts)}
				},
				func() scopedResourceDiff {
					return scopedResourceDiff{ns, getUnusedRoleBindings(clientset, ns, clusterRoleNames, scanOpts, collectOpts)}
				},
			)
		}
	}

	if includeNonNamespaced {
		jobs = append(jobs,
			func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedCrds(apiExtClient, dynamicClient, scanOpts)}
			},
			func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedPvs(clientset, scanOpts)}
			},
			func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedClusterRoles(clientset, scanOpts)}
			},
			func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedClusterRoleBindings(clientset, scanOpts, collectOpts)}
			},
			func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedStorageClasses(clientset, scanOpts)}
			},
			func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedVolumeAttachments(clientset, scanOpts)}
			},
			func() scopedResourceDiff {
				return scopedResourceDiff{"", getUnusedPriorityClasses(clientset, scanOpts)}
			},
		)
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
		for _, ns := range namespaces {
			resources[ns] = make(map[string][]ResourceInfo)
		}
		if includeNonNamespaced {
			resources[""] = make(map[string][]ResourceInfo)
		}
		for _, res := range results {
			if res.diff.resourceType == "" {
				continue
			}
			if _, ok := resources[res.namespace]; !ok {
				resources[res.namespace] = make(map[string][]ResourceInfo)
			}
			resources[res.namespace][res.diff.resourceType] = res.diff.diff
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

func collectUnusedAll(
	filterOpts *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	opts common.Opts,
) (map[string]map[string][]ResourceInfo, error) {
	if isNamespacedFlagUsed() {
		if opts.Namespaced {
			return collectUnusedAllWithScope(filterOpts, clientset, apiExtClient, dynamicClient, opts, true, false)
		}
		return collectUnusedAllWithScope(filterOpts, clientset, apiExtClient, dynamicClient, opts, false, true)
	}

	includeNonNamespaced := filterOpts == nil || len(filterOpts.IncludeNamespaces) == 0
	return collectUnusedAllWithScope(filterOpts, clientset, apiExtClient, dynamicClient, opts, true, includeNonNamespaced)
}

func GetUnusedAllNamespaced(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	resources, err := collectUnusedAllWithScope(filterOpts, clientset, nil, nil, opts, true, false)
	if err != nil {
		return "", err
	}
	return formatUnusedResources(filterOpts.RequestContext(), resources, outputFormat, opts)
}

func GetUnusedAllNonNamespaced(filterOpts *filters.Options, clientset kubernetes.Interface, apiExtClient apiextensionsclientset.Interface, dynamicClient dynamic.Interface, outputFormat string, opts common.Opts) (string, error) {
	resources, err := collectUnusedAllWithScope(filterOpts, clientset, apiExtClient, dynamicClient, opts, false, true)
	if err != nil {
		return "", err
	}
	return formatUnusedResources(filterOpts.RequestContext(), resources, outputFormat, opts)
}

func GetUnusedAll(filterOpts *filters.Options, clientset kubernetes.Interface, apiExtClient apiextensionsclientset.Interface, dynamicClient dynamic.Interface, outputFormat string, opts common.Opts) (string, error) {
	resources, err := collectUnusedAll(filterOpts, clientset, apiExtClient, dynamicClient, opts)
	if err != nil {
		return "", err
	}
	return formatUnusedResources(filterOpts.RequestContext(), resources, outputFormat, opts)
}

func SetNamespacedFlagState(isFlagUsed bool) {
	namespacedFlagMu.Lock()
	NamespacedFlagUsed = isFlagUsed
	namespacedFlagMu.Unlock()
}

func isNamespacedFlagUsed() bool {
	namespacedFlagMu.RLock()
	defer namespacedFlagMu.RUnlock()
	return NamespacedFlagUsed
}
