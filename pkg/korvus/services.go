package korvus

import (
	_ "embed"
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/services/services.json
var servicesConfig []byte

const serviceNameLabelKey = "kubernetes.io/service-name"

func processNamespaceServices(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	services, err := listServices(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	endpointSlices, err := listEndpointSlices(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	// Group EndpointSlices by service name so multi-slice Services are evaluated
	// holistically: a Service is unused only when ALL of its slices have 0 endpoints.
	serviceHasEndpoints := make(map[string]bool)
	for _, slice := range endpointSlices.Items {
		svcName := slice.Labels[serviceNameLabelKey]
		if svcName == "" {
			continue
		}
		if len(slice.Endpoints) > 0 {
			serviceHasEndpoints[svcName] = true
		}
	}

	var unusedServices []ResourceInfo
	reported := make(map[string]struct{}, len(services.Items))

	for i := range services.Items {
		service := &services.Items[i]

		// Evaluate ownerReferences, filters, and exceptions on the Service itself
		// rather than on EndpointSlices (which are always owned by their Service).
		if filterOpts.IgnoreOwnerReferences && len(service.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(service, filterOpts); pass {
			continue
		}

		if CheckFinalizers(service.Finalizers, service.DeletionTimestamp) {
			if _, exists := reported[service.Name]; !exists {
				reported[service.Name] = struct{}{}
				unusedServices = append(unusedServices, ResourceInfo{Name: service.Name, Reason: pendingDeletionReason})
			}
			continue
		}

		if filters.IsMarkedUnused(service) {
			if _, exists := reported[service.Name]; !exists {
				reported[service.Name] = struct{}{}
				unusedServices = append(unusedServices, ResourceInfo{Name: service.Name, Reason: "Marked with unused label"})
			}
			continue
		}

		if exceptions.Services.Match(service.Name, service.Namespace) {
			continue
		}

		// ExternalName Services resolve via DNS CNAME and do not have EndpointSlices.
		if service.Spec.Type == corev1.ServiceTypeExternalName {
			continue
		}

		if !serviceHasEndpoints[service.Name] {
			if _, exists := reported[service.Name]; !exists {
				reported[service.Name] = struct{}{}
				unusedServices = append(unusedServices, ResourceInfo{Name: service.Name, Reason: "Service has no endpointslices"})
			}
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedServices, err = DeleteResourceWithOptions(ctx, unusedServices, clientset, namespace, "Service", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete Service %s in namespace %s: %v\n", unusedServices, namespace, err)
		}
	}

	return unusedServices, nil
}

func GetUnusedServices(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceServices(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}

		switch opts.GroupBy {
		case "namespace":
			if diff != nil {
				resources[namespace] = make(map[string][]ResourceInfo)
				resources[namespace]["Service"] = diff
			}
		case "resource":
			if diff != nil {
				appendResources(resources, "Service", namespace, diff)
			}
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
