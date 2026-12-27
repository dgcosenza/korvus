package korvus

import (
	"context"
	"fmt"
	"os"

	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func loadServiceNameSet(ctx context.Context, clientset kubernetes.Interface, namespace string) (sets.Set[string], bool) {
	services, err := listServices(ctx, clientset, namespace, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: failed to list Services in namespace %s, assuming ingress backends exist: %v\n", namespace, err)
		return nil, false
	}
	names := sets.New[string]()
	for _, svc := range services.Items {
		names.Insert(svc.Name)
	}
	return names, true
}

func validateServiceBackendWithSet(backend *networkingv1.IngressBackend, serviceNames sets.Set[string], haveServiceList bool) bool {
	if backend == nil {
		return false
	}
	if backend.Service != nil {
		if !haveServiceList {
			return true
		}
		return serviceNames.Has(backend.Service.Name)
	}
	return backend.Resource != nil
}

func isIngressUsed(ingress *networkingv1.Ingress, serviceNames sets.Set[string], haveServiceList bool) bool {
	if ingress.Spec.DefaultBackend != nil && validateServiceBackendWithSet(ingress.Spec.DefaultBackend, serviceNames, haveServiceList) {
		return true
	}

	for _, rule := range ingress.Spec.Rules {
		if rule.HTTP == nil {
			continue
		}
		for i := range rule.HTTP.Paths {
			if validateServiceBackendWithSet(&rule.HTTP.Paths[i].Backend, serviceNames, haveServiceList) {
				return true
			}
		}
	}

	return false
}

func retrieveUsedIngress(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options) ([]string, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())
	ingresses, err := listIngresses(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	serviceNames, haveServiceList := loadServiceNameSet(ctx, clientset, namespace)
	usedIngresses := make([]string, 0)

	for i := range ingresses.Items {
		ingress := &ingresses.Items[i]
		if pass, _ := filter.RunObject(ingress, filterOpts); pass {
			continue
		}
		if isIngressUsed(ingress, serviceNames, haveServiceList) {
			usedIngresses = append(usedIngresses, ingress.Name)
		}
	}
	return usedIngresses, nil
}

func processNamespaceIngresses(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())
	ingresses, err := listIngresses(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	serviceNames, haveServiceList := loadServiceNameSet(ctx, clientset, namespace)

	var diff []ResourceInfo
	var markedUnused []ResourceInfo

	for i := range ingresses.Items {
		ingress := &ingresses.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(ingress.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(ingress, filterOpts); pass {
			continue
		}

		if CheckFinalizers(ingress.Finalizers, ingress.DeletionTimestamp) {
			markedUnused = append(markedUnused, ResourceInfo{Name: ingress.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(ingress) {
			markedUnused = append(markedUnused, ResourceInfo{Name: ingress.Name, Reason: "Marked with unused label"})
			continue
		}

		if !isIngressUsed(ingress, serviceNames, haveServiceList) {
			diff = append(diff, ResourceInfo{Name: ingress.Name, Reason: "Ingress does not have a valid backend service"})
		}
	}

	diff = append(diff, markedUnused...)
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(ctx, diff, clientset, namespace, "Ingress", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete Ingress %s in namespace %s: %v\n", diff, namespace, err)
		}
	}
	return diff, nil
}

func GetUnusedIngresses(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceIngresses(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Ingress"] = diff
		case "resource":
			appendResources(resources, "Ingress", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
