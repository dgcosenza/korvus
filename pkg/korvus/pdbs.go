package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/pdbs/pdbs.json
var pdbsConfig []byte

func processNamespacePdbs(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())
	var unusedPdbs []ResourceInfo
	pdbs, err := clientset.PolicyV1().PodDisruptionBudgets(namespace).List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	for i := range pdbs.Items {
		pdb := &pdbs.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(pdb.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(pdb, filterOpts); pass {
			continue
		}

		if CheckFinalizers(pdb.Finalizers, pdb.DeletionTimestamp) {
			unusedPdbs = append(unusedPdbs, ResourceInfo{Name: pdb.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(pdb) {
			unusedPdbs = append(unusedPdbs, ResourceInfo{Name: pdb.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.Pdbs.Match(pdb.Name, pdb.Namespace) {
			continue
		}

		selector := pdb.Spec.Selector
		if selector == nil || (len(selector.MatchLabels) == 0 && len(selector.MatchExpressions) == 0) {
			hasRunningPods, err := validateRunningPods(ctx, clientset, namespace)
			if err != nil {
				return nil, err
			}
			if !hasRunningPods {
				unusedPdbs = append(unusedPdbs, ResourceInfo{Name: pdb.Name, Reason: "Pdb matches every pod (empty selector) but 0 pods run"})
			}
			continue
		}

		hasMatchingTemplates, err := validateMatchingTemplates(ctx, clientset, namespace, selector)
		if err != nil {
			return nil, err
		}

		hasMatchingWorkloads, err := validateMatchingWorkloads(ctx, clientset, namespace, selector)
		if err != nil {
			return nil, err
		}

		if !hasMatchingTemplates && !hasMatchingWorkloads {
			unusedPdbs = append(unusedPdbs, ResourceInfo{Name: pdb.Name, Reason: "Pdb is not referencing any deployments, statefulsets or pods"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedPdbs, err = DeleteResourceWithOptions(ctx, unusedPdbs, clientset, namespace, "PDB", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete PDB %s in namespace %s: %v\n", unusedPdbs, namespace, err)
		}
	}

	return unusedPdbs, nil
}

func validateRunningPods(ctx context.Context, clientset kubernetes.Interface, namespace string) (bool, error) {
	pods, err := listPods(ctx, clientset, namespace, "")
	if err != nil {
		return false, err
	}

	for _, pod := range pods.Items {
		if pod.DeletionTimestamp == nil && pod.Status.Phase == corev1.PodRunning {
			return true, nil
		}
	}

	return false, nil
}

func validateMatchingTemplates(ctx context.Context, clientset kubernetes.Interface, namespace string, selector *metav1.LabelSelector) (bool, error) {
	labelSelector, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return false, err
	}

	deployments, err := listDeployments(ctx, clientset, namespace, "")
	if err != nil {
		return false, err
	}

	for _, deployment := range deployments.Items {
		if labelSelector.Matches(labels.Set(deployment.Spec.Template.Labels)) {
			return true, nil
		}
	}

	statefulSets, err := listStatefulSets(ctx, clientset, namespace, "")
	if err != nil {
		return false, err
	}

	for _, statefulSet := range statefulSets.Items {
		if labelSelector.Matches(labels.Set(statefulSet.Spec.Template.Labels)) {
			return true, nil
		}
	}

	return false, nil
}

func validateMatchingWorkloads(ctx context.Context, clientset kubernetes.Interface, namespace string, selector *metav1.LabelSelector) (bool, error) {
	labelSelector, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return false, err
	}

	pods, err := listPods(ctx, clientset, namespace, "")
	if err != nil {
		return false, err
	}
	for _, pod := range pods.Items {
		if labelSelector.Matches(labels.Set(pod.Labels)) {
			return true, nil
		}
	}

	return false, nil
}

func GetUnusedPdbs(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespacePdbs(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Pdb"] = diff
		case "resource":
			appendResources(resources, "Pdb", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
