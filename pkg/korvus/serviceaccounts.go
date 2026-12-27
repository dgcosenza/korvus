package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"

	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/serviceaccounts/serviceaccounts.json
var serviceAccountsConfig []byte

func getServiceAccountsFromClusterRoleBindings(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, error) {
	clusterRoleBindings, err := listClusterRoleBindings(ctx, clientset, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster role bindings for namespace %s: %w", namespace, err)
	}

	var serviceAccounts []string
	for _, crb := range clusterRoleBindings.Items {
		for _, subject := range crb.Subjects {
			if subject.Kind == "ServiceAccount" && subject.Namespace == namespace {
				serviceAccounts = append(serviceAccounts, subject.Name)
			}
		}
	}

	return serviceAccounts, nil
}

func getServiceAccountsFromRoleBindings(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, error) {
	roleBindings, err := listRoleBindings(ctx, clientset, namespace, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list role bindings in namespace %s: %w", namespace, err)
	}

	var serviceAccounts []string
	for _, rb := range roleBindings.Items {
		for _, subject := range rb.Subjects {
			if subject.Kind != "ServiceAccount" {
				continue
			}
			subjectNs := subject.Namespace
			if subjectNs == "" {
				subjectNs = rb.Namespace
			}
			if subjectNs == namespace {
				serviceAccounts = append(serviceAccounts, subject.Name)
			}
		}
	}

	return serviceAccounts, nil
}

func retrieveUsedSA(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, []string, []string, error) {
	var podServiceAccounts []string

	pods, err := listPods(ctx, clientset, namespace, "")
	if err != nil {
		return nil, nil, nil, err
	}

	for _, pod := range pods.Items {
		if pod.Spec.ServiceAccountName != "" {
			podServiceAccounts = append(podServiceAccounts, pod.Spec.ServiceAccountName)
		}
	}

	roleServiceAccounts, err := getServiceAccountsFromRoleBindings(ctx, clientset, namespace)
	if err != nil {
		return nil, nil, nil, err
	}
	clusterRoleServiceAccounts, err := getServiceAccountsFromClusterRoleBindings(ctx, clientset, namespace)
	if err != nil {
		return nil, nil, nil, err
	}
	return podServiceAccounts, roleServiceAccounts, clusterRoleServiceAccounts, nil
}

// existingServiceAccountNames returns the names of all ServiceAccounts in the namespace.
// It applies no filters or usage override labels so callers can check object existence.
func existingServiceAccountNames(ctx context.Context, clientset kubernetes.Interface, namespace string) (sets.Set[string], error) {
	serviceAccounts, err := listServiceAccounts(ctx, clientset, namespace, "")
	if err != nil {
		return nil, err
	}

	names := sets.New[string]()
	for _, serviceAccount := range serviceAccounts.Items {
		names.Insert(serviceAccount.Name)
	}
	return names, nil
}

func retrieveServiceAccountNames(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options) ([]string, []ResourceInfo, error) {
	serviceaccounts, err := listServiceAccounts(filterOpts.RequestContext(), clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, 0, len(serviceaccounts.Items))
	var unusedServiceAccountNames []ResourceInfo

	for i := range serviceaccounts.Items {
		serviceaccount := &serviceaccounts.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(serviceaccount.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(serviceaccount, filterOpts); pass {
			continue
		}

		if CheckFinalizers(serviceaccount.Finalizers, serviceaccount.DeletionTimestamp) {
			unusedServiceAccountNames = append(unusedServiceAccountNames, ResourceInfo{Name: serviceaccount.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(serviceaccount) {
			unusedServiceAccountNames = append(unusedServiceAccountNames, ResourceInfo{Name: serviceaccount.Name, Reason: "Marked with unused label"})
			continue
		}

		names = append(names, serviceaccount.Name)
	}
	return names, unusedServiceAccountNames, nil
}

func processNamespaceSA(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	podSAs, roleSAs, clusterRoleSAs, err := retrieveUsedSA(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}
	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	usedServiceAccounts := make([]string, 0, len(podSAs)+len(roleSAs)+len(clusterRoleSAs))
	usedServiceAccounts = append(usedServiceAccounts, podSAs...)
	usedServiceAccounts = append(usedServiceAccounts, roleSAs...)
	usedServiceAccounts = append(usedServiceAccounts, clusterRoleSAs...)

	serviceAccountNames, unusedServiceAccountNames, err := retrieveServiceAccountNames(clientset, namespace, filterOpts)
	if err != nil {
		return nil, err
	}

	var unusedServiceAccounts []ResourceInfo

	for _, name := range CalculateResourceDifference(usedServiceAccounts, serviceAccountNames) {
		if exceptions.ServiceAccounts.Match(name, namespace) {
			continue
		}
		unusedServiceAccounts = append(unusedServiceAccounts, ResourceInfo{Name: name, Reason: "ServiceAccount is not in use"})
	}

	unusedServiceAccounts = append(unusedServiceAccounts, unusedServiceAccountNames...)
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedServiceAccounts, err = DeleteResourceWithOptions(ctx, unusedServiceAccounts, clientset, namespace, "ServiceAccount", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete ServiceAccount %s in namespace %s: %v\n", unusedServiceAccounts, namespace, err)
		}
	}
	return unusedServiceAccounts, nil
}

func GetUnusedServiceAccounts(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceSA(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["ServiceAccount"] = diff
		case "resource":
			appendResources(resources, "ServiceAccount", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
