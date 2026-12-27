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

//go:embed exceptions/roles/roles.json
var rolesConfig []byte

func retrieveUsedRoles(ctx context.Context, clientset kubernetes.Interface, namespace string) ([]string, error) {
	roleBindings, err := listRoleBindings(ctx, clientset, namespace, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list role bindings in namespace %s: %w", namespace, err)
	}

	usedRoles := make(map[string]struct{})
	for _, rb := range roleBindings.Items {
		if rb.RoleRef.Kind == "Role" {
			usedRoles[rb.RoleRef.Name] = struct{}{}
		}
	}

	usedRoleNames := make([]string, 0, len(usedRoles))
	for role := range usedRoles {
		usedRoleNames = append(usedRoleNames, role)
	}

	return usedRoleNames, nil
}

// existingRoleNames returns the names of all Roles in the namespace. It applies no filters,
// exceptions or usage override labels so callers can verify Role existence.
func existingRoleNames(ctx context.Context, clientset kubernetes.Interface, namespace string) (sets.Set[string], error) {
	roles, err := listRoles(ctx, clientset, namespace, "")
	if err != nil {
		return nil, err
	}

	names := sets.New[string]()
	for _, role := range roles.Items {
		names.Insert(role.Name)
	}
	return names, nil
}

func retrieveRoleNames(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options) ([]string, []ResourceInfo, error) {
	roles, err := listRoles(filterOpts.RequestContext(), clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, nil, err
	}

	var unusedRoleNames []ResourceInfo
	names := make([]string, 0, len(roles.Items))
	for i := range roles.Items {
		role := &roles.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(role.OwnerReferences) > 0 {
			continue
		}
		if pass, _ := filter.RunObject(role, filterOpts); pass {
			continue
		}

		if CheckFinalizers(role.Finalizers, role.DeletionTimestamp) {
			unusedRoleNames = append(unusedRoleNames, ResourceInfo{Name: role.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(role) {
			unusedRoleNames = append(unusedRoleNames, ResourceInfo{Name: role.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.Roles.Match(role.Name, role.Namespace) {
			continue
		}
		names = append(names, role.Name)
	}
	return names, unusedRoleNames, nil
}

func processNamespaceRoles(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	usedRoles, err := retrieveUsedRoles(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	roleInfos, unusedRoleNames, err := retrieveRoleNames(clientset, namespace, filterOpts)
	if err != nil {
		return nil, err
	}

	var diff []ResourceInfo
	for _, name := range CalculateResourceDifference(usedRoles, roleInfos) {
		diff = append(diff, ResourceInfo{Name: name, Reason: "Role is not used in any RoleBinding"})
	}

	diff = append(diff, unusedRoleNames...)
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(ctx, diff, clientset, namespace, "Role", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete Role %s in namespace %s: %v\n", diff, namespace, err)
		}
	}
	return diff, nil
}

func GetUnusedRoles(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceRoles(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Role"] = diff
		case "resource":
			appendResources(resources, "Role", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
