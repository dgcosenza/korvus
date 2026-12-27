package korvus

import (
	"fmt"
	"os"

	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func processPvs(clientset kubernetes.Interface, filterOpts *filters.Options) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	pvs, err := listPersistentVolumes(ctx, clientset, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	var unusedPvs []ResourceInfo

	for i := range pvs.Items {
		pv := &pvs.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(pv.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(pv, filterOpts); pass {
			continue
		}

		if CheckFinalizers(pv.Finalizers, pv.DeletionTimestamp) {
			unusedPvs = append(unusedPvs, ResourceInfo{Name: pv.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(pv) {
			unusedPvs = append(unusedPvs, ResourceInfo{Name: pv.Name, Reason: "Marked with unused label"})
			continue
		}

		if pv.Status.Phase != "Bound" {
			unusedPvs = append(unusedPvs, ResourceInfo{Name: pv.Name, Reason: "Persistent Volume is not in use"})
		}
	}

	return unusedPvs, nil
}

func GetUnusedPvs(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	resources := make(map[string]map[string][]ResourceInfo)
	diff, err := processPvs(clientset, scanOpts)
	if err != nil {
		return "", fmt.Errorf("failed to process pvs: %w", err)
	}
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(scanOpts.RequestContext(), diff, clientset, "", "PV", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete PV %s: %v\n", diff, err)
		}
	}
	switch opts.GroupBy {
	case "namespace":
		resources[""] = make(map[string][]ResourceInfo)
		resources[""]["Pv"] = diff
	case "resource":
		appendResources(resources, "Pv", "", diff)
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
