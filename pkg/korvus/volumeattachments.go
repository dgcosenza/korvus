package korvus

import (
	"fmt"
	"os"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func processVolumeAttachments(clientset kubernetes.Interface, filterOpts *filters.Options) ([]ResourceInfo, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())
	vaList, err := clientset.StorageV1().VolumeAttachments().List(ctx, metav1.ListOptions{
		LabelSelector: filterOpts.IncludeLabels,
	})
	if err != nil {
		return nil, err
	}

	if len(vaList.Items) == 0 {
		return nil, nil
	}

	// Preload PVs, Nodes, and CSIDrivers via ClusterCache to eliminate N+1 Get loops.
	var (
		pvNames        sets.Set[string]
		havePVs        bool
		nodeNames      sets.Set[string]
		haveNodes      bool
		csiDriverNames sets.Set[string]
		haveCSIDrivers bool
	)

	if pvs, err := listPersistentVolumes(ctx, clientset, ""); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to list PersistentVolumes, assuming they exist: %v\n", err)
	} else {
		pvNames = sets.New[string]()
		for _, pv := range pvs.Items {
			pvNames.Insert(pv.Name)
		}
		havePVs = true
	}

	if nodes, err := listNodes(ctx, clientset); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to list Nodes, assuming they exist: %v\n", err)
	} else {
		nodeNames = sets.New[string]()
		for _, node := range nodes.Items {
			nodeNames.Insert(node.Name)
		}
		haveNodes = true
	}

	if drivers, err := listCSIDrivers(ctx, clientset); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to list CSIDrivers, assuming they exist: %v\n", err)
	} else {
		csiDriverNames = sets.New[string]()
		for _, driver := range drivers.Items {
			csiDriverNames.Insert(driver.Name)
		}
		haveCSIDrivers = true
	}

	var unusedVAtts []ResourceInfo

	for i := range vaList.Items {
		va := &vaList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(va.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(va, filterOpts); pass {
			continue
		}

		if CheckFinalizers(va.Finalizers, va.DeletionTimestamp) {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(va) {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: "Marked with unused label"})
			continue
		}

		pvName := va.Spec.Source.PersistentVolumeName
		if pvName == nil || *pvName == "" {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: "No PersistentVolume specified in VolumeAttachment"})
			continue
		}
		if havePVs && !pvNames.Has(*pvName) {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: fmt.Sprintf("PersistentVolume %s does not exist", *pvName)})
			continue
		}

		nodeName := va.Spec.NodeName
		if nodeName == "" {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: "No node specified in VolumeAttachment"})
			continue
		}
		if haveNodes && !nodeNames.Has(nodeName) {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: fmt.Sprintf("Node %s does not exist", nodeName)})
			continue
		}

		attacher := va.Spec.Attacher
		if attacher == "" {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: "No attacher specified in VolumeAttachment"})
			continue
		}
		if haveCSIDrivers && !csiDriverNames.Has(attacher) {
			unusedVAtts = append(unusedVAtts, ResourceInfo{Name: va.Name, Reason: fmt.Sprintf("CSIDriver %s does not exist", attacher)})
			continue
		}
	}

	return unusedVAtts, nil
}

func GetUnusedVolumeAttachments(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	resources := make(map[string]map[string][]ResourceInfo)
	diff, err := processVolumeAttachments(clientset, scanOpts)
	if err != nil {
		return "", fmt.Errorf("failed to process volume attachments: %w", err)
	}
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(scanOpts.RequestContext(), diff, clientset, "", "VolumeAttachment", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete VolumeAttachments: %v\n", err)
		}
	}
	switch opts.GroupBy {
	case "namespace":
		resources[""] = make(map[string][]ResourceInfo)
		resources[""]["VolumeAttachment"] = diff
	case "resource":
		appendResources(resources, "VolumeAttachment", "", diff)
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
