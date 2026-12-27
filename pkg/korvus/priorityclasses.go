package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/priorityclasses/priorityclasses.json
var priorityClassesConfig []byte

func retrieveUsedPriorityClasses(ctx context.Context, clientset kubernetes.Interface) ([]string, error) {
	pods, err := listPods(ctx, clientset, "", "")
	if err != nil {
		return nil, fmt.Errorf("failed to list Pods: %w", err)
	}

	var usedPriorityClasses []string
	for _, pod := range pods.Items {
		if pod.Spec.PriorityClassName != "" {
			usedPriorityClasses = append(usedPriorityClasses, pod.Spec.PriorityClassName)
		}
	}

	return usedPriorityClasses, nil
}

func processPriorityClasses(clientset kubernetes.Interface, filterOpts *filters.Options) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	pcs, err := clientset.SchedulingV1().PriorityClasses().List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var unusedPriorityClasses []ResourceInfo
	priorityClassNames := make([]string, 0, len(pcs.Items))

	for i := range pcs.Items {
		pc := &pcs.Items[i]

		if pc.GlobalDefault {
			continue
		}

		if filterOpts.IgnoreOwnerReferences && len(pc.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(pc, filterOpts); pass {
			continue
		}

		if CheckFinalizers(pc.Finalizers, pc.DeletionTimestamp) {
			unusedPriorityClasses = append(unusedPriorityClasses, ResourceInfo{Name: pc.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(pc) {
			unusedPriorityClasses = append(unusedPriorityClasses, ResourceInfo{Name: pc.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.PriorityClasses.Match(pc.Name, "") {
			continue
		}

		priorityClassNames = append(priorityClassNames, pc.Name)
	}

	usedPriorityClasses, err := retrieveUsedPriorityClasses(ctx, clientset)
	if err != nil {
		return nil, err
	}

	diff := CalculateResourceDifference(usedPriorityClasses, priorityClassNames)
	for _, name := range diff {
		unusedPriorityClasses = append(unusedPriorityClasses, ResourceInfo{Name: name, Reason: "Not in Use"})
	}
	return unusedPriorityClasses, nil
}

func GetUnusedPriorityClasses(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	resources := make(map[string]map[string][]ResourceInfo)
	diff, err := processPriorityClasses(clientset, scanOpts)
	if err != nil {
		return "", fmt.Errorf("failed to process priorityClasses: %w", err)
	}
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(scanOpts.RequestContext(), diff, clientset, "", "PriorityClass", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete PriorityClass %s: %v\n", diff, err)
		}
	}
	switch opts.GroupBy {
	case "namespace":
		resources[""] = make(map[string][]ResourceInfo)
		resources[""]["PriorityClass"] = diff
	case "resource":
		appendResources(resources, "PriorityClass", "", diff)
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
