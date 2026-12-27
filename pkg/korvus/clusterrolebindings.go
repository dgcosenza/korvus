package korvus

import (
	"context"
	_ "embed"
	"fmt"
	"os"

	rbacv1 "k8s.io/api/rbac/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/clusterrolebindings/clusterrolebindings.json
var clusterRoleBindingsConfig []byte

// isUsingValidServiceAccountClusterScoped checks if any subject is non-ServiceAccount
// or references an existing ServiceAccount using cached per-namespace ServiceAccount lists.
func isUsingValidServiceAccountClusterScoped(ctx context.Context, subjects []rbacv1.Subject, clientset kubernetes.Interface) bool {
	for _, subject := range subjects {
		if subject.Kind != "ServiceAccount" {
			return true
		}
		if subject.Namespace == "" {
			continue
		}
		saNames, err := existingServiceAccountNames(ctx, clientset, subject.Namespace)
		if err != nil {
			if !isMissing(err) {
				fmt.Fprintf(os.Stderr, "Warning: failed to list ServiceAccounts in namespace %s, assuming %s/%s exists: %v\n", subject.Namespace, subject.Namespace, subject.Name, err)
				return true
			}
			continue
		}
		if saNames.Has(subject.Name) {
			return true
		}
	}
	return false
}

func validateClusterRoleReference(crb rbacv1.ClusterRoleBinding, clusterRoleNames sets.Set[string]) *ResourceInfo {
	if crb.RoleRef.Kind == "ClusterRole" && !clusterRoleNames.Has(crb.RoleRef.Name) {
		return &ResourceInfo{Name: crb.Name, Reason: "ClusterRoleBinding references a non-existing ClusterRole"}
	}
	return nil
}

func processClusterRoleBindings(clientset kubernetes.Interface, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())
	clusterRoleBindingsList, err := listClusterRoleBindings(ctx, clientset, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	clusterRoleNames, err := existingClusterRoleNames(ctx, clientset)
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var unusedClusterRoleBindingNames []ResourceInfo

	for i := range clusterRoleBindingsList.Items {
		crb := &clusterRoleBindingsList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(crb.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(crb, filterOpts); pass {
			continue
		}

		if CheckFinalizers(crb.Finalizers, crb.DeletionTimestamp) {
			unusedClusterRoleBindingNames = append(unusedClusterRoleBindingNames, ResourceInfo{Name: crb.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(crb) {
			unusedClusterRoleBindingNames = append(unusedClusterRoleBindingNames, ResourceInfo{Name: crb.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.ClusterRoleBindings.Match(crb.Name, "") {
			continue
		}

		clusterRoleReferenceIssue := validateClusterRoleReference(*crb, clusterRoleNames)
		if clusterRoleReferenceIssue != nil {
			unusedClusterRoleBindingNames = append(unusedClusterRoleBindingNames, *clusterRoleReferenceIssue)
			continue
		}

		if len(crb.Subjects) == 0 {
			unusedClusterRoleBindingNames = append(unusedClusterRoleBindingNames, ResourceInfo{Name: crb.Name, Reason: "ClusterRoleBinding has no subjects"})
			continue
		}

		if !isUsingValidServiceAccountClusterScoped(ctx, crb.Subjects, clientset) {
			unusedClusterRoleBindingNames = append(unusedClusterRoleBindingNames, ResourceInfo{Name: crb.Name, Reason: "ClusterRoleBinding references a non-existing ServiceAccount"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedClusterRoleBindingNames, err = DeleteResourceWithOptions(ctx, unusedClusterRoleBindingNames, clientset, "", "ClusterRoleBinding", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete ClusterRoleBinding %s: %v\n", unusedClusterRoleBindingNames, err)
		}
	}
	return unusedClusterRoleBindingNames, nil
}

func GetUnusedClusterRoleBindings(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	resources := make(map[string]map[string][]ResourceInfo)
	diff, err := processClusterRoleBindings(clientset, scanOpts, opts)
	if err != nil {
		return "", fmt.Errorf("failed to process clusterrolebindings: %w", err)
	}
	switch opts.GroupBy {
	case "namespace":
		resources[""] = make(map[string][]ResourceInfo)
		resources[""]["ClusterRoleBinding"] = diff
	case "resource":
		appendResources(resources, "ClusterRoleBinding", "", diff)
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
