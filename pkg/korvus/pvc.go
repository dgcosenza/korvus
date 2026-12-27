package korvus

import (
	"context"
	"fmt"
	"os"

	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func retrieveUsedPvcs(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, error) {
	pods, err := listPods(ctx, clientset, namespace, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list Pods in namespace %s: %w", namespace, err)
	}
	var usedPvcs []string
	for _, pod := range pods.Items {
		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim != nil {
				usedPvcs = append(usedPvcs, volume.PersistentVolumeClaim.ClaimName)
			}
			// Include ephemeral PVC naming convention: <pod-name>-<volume-name>.
			if volume.Ephemeral != nil && volume.Ephemeral.VolumeClaimTemplate != nil {
				usedPvcs = append(usedPvcs, pod.GetObjectMeta().GetName()+"-"+volume.Name)
			}
		}
	}
	return usedPvcs, nil
}

func processNamespacePvcs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	pvcs, err := listPersistentVolumeClaims(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	var unusedPvcNames []ResourceInfo
	pvcNames := make([]string, 0, len(pvcs.Items))
	for i := range pvcs.Items {
		pvc := &pvcs.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(pvc.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(pvc, filterOpts); pass {
			continue
		}

		if CheckFinalizers(pvc.Finalizers, pvc.DeletionTimestamp) {
			unusedPvcNames = append(unusedPvcNames, ResourceInfo{Name: pvc.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(pvc) {
			unusedPvcNames = append(unusedPvcNames, ResourceInfo{Name: pvc.Name, Reason: "Marked with unused label"})
			continue
		}

		pvcNames = append(pvcNames, pvc.Name)
	}

	usedPvcs, err := retrieveUsedPvcs(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	var diff []ResourceInfo
	for _, name := range CalculateResourceDifference(usedPvcs, pvcNames) {
		diff = append(diff, ResourceInfo{Name: name, Reason: "PVC is not in use"})
	}

	diff = append(diff, unusedPvcNames...)

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(ctx, diff, clientset, namespace, "PVC", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete PVC %s in namespace %s: %v\n", diff, namespace, err)
		}
	}
	return diff, nil
}

func GetUnusedPvcs(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespacePvcs(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Pvc"] = diff
		case "resource":
			appendResources(resources, "Pvc", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
