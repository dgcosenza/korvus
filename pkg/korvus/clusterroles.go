package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"sync"

	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/clusterroles/clusterroles.json
var clusterRolesConfig []byte

func retrieveUsedClusterRoles(clientset kubernetes.Interface, filterOpts *filters.Options) ([]string, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())

	// List all RoleBindings across all namespaces in one API call.
	roleBindings, err := listRoleBindings(ctx, clientset, "", "")
	if err != nil {
		return nil, fmt.Errorf("failed to list role bindings: %w", err)
	}

	usedClusterRoles := make(map[string]bool)
	for _, rb := range roleBindings.Items {
		if rb.RoleRef.Kind == "ClusterRole" {
			usedClusterRoles[rb.RoleRef.Name] = true
		}
	}

	clusterRoleBindings, err := listClusterRoleBindings(ctx, clientset, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster role bindings: %w", err)
	}

	for _, crb := range clusterRoleBindings.Items {
		if crb.RoleRef.Kind == "ClusterRole" || crb.RoleRef.Kind == "" {
			usedClusterRoles[crb.RoleRef.Name] = true
		}
	}

	clusterRoles, err := listClusterRoles(ctx, clientset, "")
	if err != nil {
		return nil, fmt.Errorf("failed to list cluster roles: %w", err)
	}

	clusterRolesMap := make(map[string]*rbacv1.ClusterRole, len(clusterRoles.Items))
	for i := range clusterRoles.Items {
		cr := &clusterRoles.Items[i]
		clusterRolesMap[cr.Name] = cr
	}

	// Propagate usage transitively through AggregationRules using a fixed-point worklist
	// and full Kubernetes LabelSelector matching (AND across MatchLabels + MatchExpressions).
	queue := make([]string, 0, len(usedClusterRoles))
	for roleName := range usedClusterRoles {
		queue = append(queue, roleName)
	}

	for len(queue) > 0 {
		currentName := queue[0]
		queue = queue[1:]

		cr, exists := clusterRolesMap[currentName]
		if !exists || cr.AggregationRule == nil || len(cr.AggregationRule.ClusterRoleSelectors) == 0 {
			continue
		}

		selectors := make([]labels.Selector, 0, len(cr.AggregationRule.ClusterRoleSelectors))
		for i := range cr.AggregationRule.ClusterRoleSelectors {
			rawSel := &cr.AggregationRule.ClusterRoleSelectors[i]
			if len(rawSel.MatchLabels) == 0 && len(rawSel.MatchExpressions) == 0 {
				continue
			}
			sel, err := metav1.LabelSelectorAsSelector(rawSel)
			if err != nil {
				return nil, fmt.Errorf("invalid aggregation selector on ClusterRole %s: %w", cr.Name, err)
			}
			selectors = append(selectors, sel)
		}
		if len(selectors) == 0 {
			continue
		}

		for i := range clusterRoles.Items {
			candidate := &clusterRoles.Items[i]
			if usedClusterRoles[candidate.Name] {
				continue
			}
			candidateLabels := labels.Set(candidate.Labels)
			for _, sel := range selectors {
				if sel.Matches(candidateLabels) {
					usedClusterRoles[candidate.Name] = true
					queue = append(queue, candidate.Name)
					break
				}
			}
		}
	}

	usedClusterRoleNames := make([]string, 0, len(usedClusterRoles))
	for role := range usedClusterRoles {
		usedClusterRoleNames = append(usedClusterRoleNames, role)
	}

	return usedClusterRoleNames, nil
}

// existingClusterRoles returns all ClusterRoles in the cluster without filters,
// exceptions, or usage overrides so callers can check ClusterRole existence.
func existingClusterRoles(ctx context.Context, clientset kubernetes.Interface) ([]rbacv1.ClusterRole, error) {
	clusterRoles, err := listClusterRoles(ctx, clientset, "")
	if err != nil {
		return nil, err
	}
	return clusterRoles.Items, nil
}

func existingClusterRoleNames(ctx context.Context, clientset kubernetes.Interface) (sets.Set[string], error) {
	clusterRoles, err := existingClusterRoles(ctx, clientset)
	if err != nil {
		return nil, err
	}

	names := sets.New[string]()
	for _, clusterRole := range clusterRoles {
		names.Insert(clusterRole.Name)
	}
	return names, nil
}

func existingClusterRoleNamesOnce(ctx context.Context, clientset kubernetes.Interface) func() (sets.Set[string], error) {
	return sync.OnceValues(func() (sets.Set[string], error) {
		return existingClusterRoleNames(ctx, clientset)
	})
}

func retrieveClusterRoleNames(clientset kubernetes.Interface, filterOpts *filters.Options) ([]string, []ResourceInfo, error) {
	clusterRolesList, err := listClusterRoles(filterOpts.RequestContext(), clientset, filterOpts.IncludeLabels)
	if err != nil {
		return nil, nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, nil, err
	}

	var unusedClusterRoles []ResourceInfo
	names := make([]string, 0, len(clusterRolesList.Items))

	for i := range clusterRolesList.Items {
		clusterRole := &clusterRolesList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(clusterRole.OwnerReferences) > 0 {
			continue
		}
		if pass, _ := filter.RunObject(clusterRole, filterOpts); pass {
			continue
		}

		if CheckFinalizers(clusterRole.Finalizers, clusterRole.DeletionTimestamp) {
			unusedClusterRoles = append(unusedClusterRoles, ResourceInfo{Name: clusterRole.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(clusterRole) {
			unusedClusterRoles = append(unusedClusterRoles, ResourceInfo{Name: clusterRole.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.ClusterRoles.Match(clusterRole.Name, clusterRole.Namespace) {
			continue
		}

		names = append(names, clusterRole.Name)
	}
	return names, unusedClusterRoles, nil
}

func processClusterRoles(clientset kubernetes.Interface, filterOpts *filters.Options) ([]ResourceInfo, error) {
	usedClusterRoles, err := retrieveUsedClusterRoles(clientset, filterOpts)
	if err != nil {
		return nil, err
	}

	clusterRoleNames, unusedClusterRoles, err := retrieveClusterRoleNames(clientset, filterOpts)
	if err != nil {
		return nil, err
	}

	var diff []ResourceInfo
	for _, name := range CalculateResourceDifference(usedClusterRoles, clusterRoleNames) {
		diff = append(diff, ResourceInfo{Name: name, Reason: "ClusterRole is not used by any RoleBinding or ClusterRoleBinding"})
	}

	diff = append(diff, unusedClusterRoles...)
	return diff, nil
}

func GetUnusedClusterRoles(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	resources := make(map[string]map[string][]ResourceInfo)
	diff, err := processClusterRoles(clientset, scanOpts)
	if err != nil {
		return "", fmt.Errorf("failed to process cluster roles: %w", err)
	}
	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if diff, err = DeleteResourceWithOptions(scanOpts.RequestContext(), diff, clientset, "", "ClusterRole", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete ClusterRole %s: %v\n", diff, err)
		}
	}
	switch opts.GroupBy {
	case "namespace":
		resources[""] = make(map[string][]ResourceInfo)
		resources[""]["ClusterRole"] = diff
	case "resource":
		appendResources(resources, "ClusterRole", "", diff)
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
