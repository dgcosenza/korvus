package korvus

import (
	"context"
	"fmt"
	"os"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func getDeploymentNameSet(ctx context.Context, clientset kubernetes.Interface, namespace string) (sets.Set[string], error) {
	deployments, err := listDeployments(ctx, clientset, namespace, "")
	if err != nil {
		return nil, err
	}
	names := sets.New[string]()
	for _, deployment := range deployments.Items {
		names.Insert(deployment.Name)
	}
	return names, nil
}

func getStatefulSetNameSet(ctx context.Context, clientset kubernetes.Interface, namespace string) (sets.Set[string], error) {
	statefulSets, err := listStatefulSets(ctx, clientset, namespace, "")
	if err != nil {
		return nil, err
	}
	names := sets.New[string]()
	for _, statefulSet := range statefulSets.Items {
		names.Insert(statefulSet.Name)
	}
	return names, nil
}

func getDeploymentNames(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, error) {
	nameSet, err := getDeploymentNameSet(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}
	return sets.List(nameSet), nil
}

func getStatefulSetNames(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, error) {
	nameSet, err := getStatefulSetNameSet(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}
	return sets.List(nameSet), nil
}

func processNamespaceHpas(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	deploymentNames, err := getDeploymentNameSet(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	statefulsetNames, err := getStatefulSetNameSet(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	hpas, err := clientset.AutoscalingV2().HorizontalPodAutoscalers(namespace).List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	var unusedHpas []ResourceInfo
	for i := range hpas.Items {
		hpa := &hpas.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(hpa.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(hpa, filterOpts); pass {
			continue
		}

		if CheckFinalizers(hpa.Finalizers, hpa.DeletionTimestamp) {
			unusedHpas = append(unusedHpas, ResourceInfo{Name: hpa.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(hpa) {
			unusedHpas = append(unusedHpas, ResourceInfo{Name: hpa.Name, Reason: "Marked with unused label"})
			continue
		}

		switch hpa.Spec.ScaleTargetRef.Kind {
		case "Deployment":
			if !deploymentNames.Has(hpa.Spec.ScaleTargetRef.Name) {
				unusedHpas = append(unusedHpas, ResourceInfo{Name: hpa.Name, Reason: "Scale target Deployment does not exist"})
			}
		case "StatefulSet":
			if !statefulsetNames.Has(hpa.Spec.ScaleTargetRef.Name) {
				unusedHpas = append(unusedHpas, ResourceInfo{Name: hpa.Name, Reason: "Scale target StatefulSet does not exist"})
			}
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedHpas, err = DeleteResourceWithOptions(ctx, unusedHpas, clientset, namespace, "HPA", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete HPA %s in namespace %s: %v\n", unusedHpas, namespace, err)
		}
	}
	return unusedHpas, nil
}

func GetUnusedHpas(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceHpas(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Hpa"] = diff
		case "resource":
			appendResources(resources, "Hpa", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
