package korvus

import (
	_ "embed"
	"fmt"
	"os"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/daemonsets/daemonsets.json
var daemonsetsConfig []byte

func processNamespaceDaemonSets(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	daemonSetsList, err := clientset.AppsV1().DaemonSets(namespace).List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var daemonSetsWithoutReplicas []ResourceInfo

	for i := range daemonSetsList.Items {
		daemonSet := &daemonSetsList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(daemonSet.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(daemonSet, filterOpts); pass {
			continue
		}

		if CheckFinalizers(daemonSet.Finalizers, daemonSet.DeletionTimestamp) {
			daemonSetsWithoutReplicas = append(daemonSetsWithoutReplicas, ResourceInfo{Name: daemonSet.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(daemonSet) {
			daemonSetsWithoutReplicas = append(daemonSetsWithoutReplicas, ResourceInfo{Name: daemonSet.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.DaemonSets.Match(daemonSet.Name, daemonSet.Namespace) {
			continue
		}

		if daemonSet.Status.CurrentNumberScheduled == 0 {
			daemonSetsWithoutReplicas = append(daemonSetsWithoutReplicas, ResourceInfo{Name: daemonSet.Name, Reason: "DaemonSet has no replicas"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if daemonSetsWithoutReplicas, err = DeleteResourceWithOptions(ctx, daemonSetsWithoutReplicas, clientset, namespace, "DaemonSet", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete DaemonSet %s in namespace %s: %v\n", daemonSetsWithoutReplicas, namespace, err)
		}
	}
	return daemonSetsWithoutReplicas, nil
}

func GetUnusedDaemonSets(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceDaemonSets(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["DaemonSet"] = diff
		case "resource":
			appendResources(resources, "DaemonSet", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
