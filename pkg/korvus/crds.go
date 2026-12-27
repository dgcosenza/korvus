package korvus

import (
	_ "embed"
	"fmt"
	"os"

	apiextensionsclientset "k8s.io/apiextensions-api/pkg/client/clientset/clientset"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/crds/crds.json
var crdsConfig []byte

func processCrds(apiExtClient apiextensionsclientset.Interface, dynamicClient dynamic.Interface, filterOpts *filters.Options) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	var unusedCRDs []ResourceInfo

	crds, err := apiExtClient.ApiextensionsV1().CustomResourceDefinitions().List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	for i := range crds.Items {
		crd := &crds.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(crd.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(crd, filterOpts); pass {
			continue
		}

		if CheckFinalizers(crd.Finalizers, crd.DeletionTimestamp) {
			unusedCRDs = append(unusedCRDs, ResourceInfo{Name: crd.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(crd) {
			unusedCRDs = append(unusedCRDs, ResourceInfo{Name: crd.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.Crds.Match(crd.Name, crd.Namespace) {
			continue
		}

		servedVersions := make([]string, 0, len(crd.Spec.Versions))
		for _, v := range crd.Spec.Versions {
			if v.Served {
				servedVersions = append(servedVersions, v.Name)
			}
		}

		if len(servedVersions) == 0 {
			continue
		}

		foundInstances := false

		for _, version := range servedVersions {
			gvr := schema.GroupVersionResource{
				Group:    crd.Spec.Group,
				Version:  version,
				Resource: crd.Spec.Names.Plural,
			}
			// Probe at most 1 instance without applying CRD-level IncludeLabels.
			instances, err := dynamicClient.Resource(gvr).Namespace("").List(ctx, metav1.ListOptions{Limit: 1})
			if err != nil {
				if isMissing(err) {
					continue
				}
				// On RBAC Forbidden, timeout, or transient API errors, conservatively assume the CRD is in use.
				fmt.Fprintf(os.Stderr, "Warning: failed to list instances for CRD %s (%s), assuming in use: %v\n", crd.Name, version, err)
				foundInstances = true
				break
			}
			if len(instances.Items) > 0 {
				foundInstances = true
				break
			}
		}

		if !foundInstances {
			unusedCRDs = append(unusedCRDs, ResourceInfo{Name: crd.Name, Reason: "CRD has no instances"})
		}
	}
	return unusedCRDs, nil
}

func GetUnusedCrds(filterOpts *filters.Options, apiExtClient apiextensionsclientset.Interface, dynamicClient dynamic.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	resources := make(map[string]map[string][]ResourceInfo)
	diff, err := processCrds(apiExtClient, dynamicClient, scanOpts)
	if err != nil {
		return "", fmt.Errorf("failed to process crds: %w", err)
	}
	switch opts.GroupBy {
	case "namespace":
		resources[""] = make(map[string][]ResourceInfo)
		resources[""]["Crd"] = diff
	case "resource":
		appendResources(resources, "Crd", "", diff)
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
