package korvus

import (
	"fmt"
	"os"

	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func processNamespaceReplicaSets(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	replicaSetList, err := listReplicaSets(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	var unusedReplicaSetNames []ResourceInfo

	for i := range replicaSetList.Items {
		replicaSet := &replicaSetList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(replicaSet.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(replicaSet, filterOpts); pass {
			continue
		}

		if CheckFinalizers(replicaSet.Finalizers, replicaSet.DeletionTimestamp) {
			unusedReplicaSetNames = append(unusedReplicaSetNames, ResourceInfo{Name: replicaSet.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(replicaSet) {
			unusedReplicaSetNames = append(unusedReplicaSetNames, ResourceInfo{Name: replicaSet.Name, Reason: "Marked with unused label"})
			continue
		}

		// If the ReplicaSet has spec.replicas == 0 and no available, ready, or fully labeled replicas, consider it unused.
		if replicaSet.Spec.Replicas != nil && *replicaSet.Spec.Replicas == 0 &&
			replicaSet.Status.AvailableReplicas == 0 &&
			replicaSet.Status.ReadyReplicas == 0 &&
			replicaSet.Status.FullyLabeledReplicas == 0 {
			unusedReplicaSetNames = append(unusedReplicaSetNames, ResourceInfo{Name: replicaSet.Name, Reason: "ReplicaSet is not in use"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedReplicaSetNames, err = DeleteResourceWithOptions(ctx, unusedReplicaSetNames, clientset, namespace, "ReplicaSet", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete ReplicaSet %s in namespace %s: %v\n", unusedReplicaSetNames, namespace, err)
		}
	}
	return unusedReplicaSetNames, nil
}

func GetUnusedReplicaSets(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceReplicaSets(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["ReplicaSet"] = diff
		case "resource":
			appendResources(resources, "ReplicaSet", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
