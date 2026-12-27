package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"

	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/storageclasses/storageclasses.json
var storageClassesConfig []byte

const (
	defaultStorageClassAnnotation     = "storageclass.kubernetes.io/is-default-class"
	betaDefaultStorageClassAnnotation = "storageclass.beta.kubernetes.io/is-default-class"
)

func isDefaultStorageClass(sc *storagev1.StorageClass) bool {
	if sc == nil || sc.Annotations == nil {
		return false
	}
	return sc.Annotations[defaultStorageClassAnnotation] == "true" ||
		sc.Annotations[betaDefaultStorageClassAnnotation] == "true"
}

func retrieveUsedStorageClasses(ctx context.Context, clientset kubernetes.Interface) ([]string, error) {
	pvs, err := listPersistentVolumes(ctx, clientset, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list PVs: %w", err)
	}

	pvcs, err := listPersistentVolumeClaims(ctx, clientset, "", "")
	if err != nil {
		return nil, fmt.Errorf("failed to list PVCs: %w", err)
	}

	var usedStorageClasses []string

	for _, pv := range pvs.Items {
		if pv.Spec.StorageClassName != "" {
			usedStorageClasses = append(usedStorageClasses, pv.Spec.StorageClassName)
		}
	}

	for _, pvc := range pvcs.Items {
		if pvc.Spec.StorageClassName != nil && *pvc.Spec.StorageClassName != "" {
			usedStorageClasses = append(usedStorageClasses, *pvc.Spec.StorageClassName)
		}
	}

	return usedStorageClasses, nil
}

func processStorageClasses(clientset kubernetes.Interface, filterOpts *filters.Options) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	scs, err := clientset.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var unusedStorageClasses []ResourceInfo
	storageClassNames := make([]string, 0, len(scs.Items))

	for i := range scs.Items {
		sc := &scs.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(sc.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(sc, filterOpts); pass {
			continue
		}

		if CheckFinalizers(sc.Finalizers, sc.DeletionTimestamp) {
			unusedStorageClasses = append(unusedStorageClasses, ResourceInfo{Name: sc.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(sc) {
			unusedStorageClasses = append(unusedStorageClasses, ResourceInfo{Name: sc.Name, Reason: "Marked with unused label"})
			continue
		}

		if isDefaultStorageClass(sc) {
			continue
		}

		if exceptions.StorageClasses.Match(sc.Name, sc.Namespace) {
			continue
		}

		storageClassNames = append(storageClassNames, sc.Name)
	}

	usedStorageClasses, err := retrieveUsedStorageClasses(ctx, clientset)
	if err != nil {
		return nil, err
	}

	diff := CalculateResourceDifference(usedStorageClasses, storageClassNames)
	for _, name := range diff {
		unusedStorageClasses = append(unusedStorageClasses, ResourceInfo{Name: name, Reason: "Not in Use"})
	}
	return unusedStorageClasses, nil
}

func GetUnusedStorageClasses(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	resources := make(map[string]map[string][]ResourceInfo)
	diff, err := processStorageClasses(clientset, scanOpts)
	if err != nil {
		return "", fmt.Errorf("failed to process storageClasses: %w", err)
	}
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(scanOpts.RequestContext(), diff, clientset, "", "StorageClass", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete StorageClass %s: %v\n", diff, err)
		}
	}
	switch opts.GroupBy {
	case "namespace":
		resources[""] = make(map[string][]ResourceInfo)
		resources[""]["StorageClass"] = diff
	case "resource":
		appendResources(resources, "StorageClass", "", diff)
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
