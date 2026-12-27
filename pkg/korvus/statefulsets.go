package korvus

import (
	_ "embed"
	"fmt"
	"os"

	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/statefulsets/statefulsets.json
var statefulsetConfig []byte

func processNamespaceStatefulSets(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	statefulSetsList, err := listStatefulSets(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var statefulSetsWithoutReplicas []ResourceInfo

	for i := range statefulSetsList.Items {
		statefulSet := &statefulSetsList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(statefulSet.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(statefulSet, filterOpts); pass {
			continue
		}

		if CheckFinalizers(statefulSet.Finalizers, statefulSet.DeletionTimestamp) {
			statefulSetsWithoutReplicas = append(statefulSetsWithoutReplicas, ResourceInfo{Name: statefulSet.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(statefulSet) {
			statefulSetsWithoutReplicas = append(statefulSetsWithoutReplicas, ResourceInfo{Name: statefulSet.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.StatefulSets.Match(statefulSet.Name, namespace) {
			continue
		}

		if statefulSet.Spec.Replicas != nil && *statefulSet.Spec.Replicas == 0 {
			statefulSetsWithoutReplicas = append(statefulSetsWithoutReplicas, ResourceInfo{Name: statefulSet.Name, Reason: "StatefulSet has no replicas"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if statefulSetsWithoutReplicas, err = DeleteResourceWithOptions(ctx, statefulSetsWithoutReplicas, clientset, namespace, "StatefulSet", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete StatefulSet %s in namespace %s: %v\n", statefulSetsWithoutReplicas, namespace, err)
		}
	}

	return statefulSetsWithoutReplicas, nil
}

func GetUnusedStatefulSets(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceStatefulSets(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			if diff != nil {
				resources[namespace] = make(map[string][]ResourceInfo)
				resources[namespace]["StatefulSet"] = diff
			}
		case "resource":
			if diff != nil {
				appendResources(resources, "StatefulSet", namespace, diff)
			}
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
