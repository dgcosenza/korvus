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

//go:embed exceptions/rolebindings/rolebindings.json
var roleBindingsConfig []byte

func filterSubjects(subjects []rbacv1.Subject, kind string) []rbacv1.Subject {
	var matching []rbacv1.Subject
	for _, subject := range subjects {
		if subject.Kind == kind {
			matching = append(matching, subject)
		}
	}
	return matching
}

// isUsingValidServiceAccount checks whether at least one ServiceAccount subject exists.
// Subjects in the RoleBinding's namespace use the preloaded set; cross-namespace subjects
// use ClusterCache-backed namespace ServiceAccount listing to avoid N+1 API calls.
func isUsingValidServiceAccount(ctx context.Context, clientset kubernetes.Interface, namespace string, serviceAccounts []rbacv1.Subject, serviceAccountNames sets.Set[string]) bool {
	for _, sa := range serviceAccounts {
		if sa.Namespace == "" || sa.Namespace == namespace {
			if serviceAccountNames.Has(sa.Name) {
				return true
			}
			continue
		}

		otherNames, err := existingServiceAccountNames(ctx, clientset, sa.Namespace)
		if err != nil {
			if !isMissing(err) {
				fmt.Fprintf(os.Stderr, "Warning: failed to list ServiceAccounts in namespace %s, assuming %s/%s exists: %v\n", sa.Namespace, sa.Namespace, sa.Name, err)
				return true
			}
			continue
		}
		if otherNames.Has(sa.Name) {
			return true
		}
	}
	return false
}

func validateRoleReference(rb rbacv1.RoleBinding, roleNames, clusterRoleNames sets.Set[string]) *ResourceInfo {
	if rb.RoleRef.Kind == "Role" && !roleNames.Has(rb.RoleRef.Name) {
		return &ResourceInfo{Name: rb.Name, Reason: "RoleBinding references a non-existing Role"}
	}

	if rb.RoleRef.Kind == "ClusterRole" && !clusterRoleNames.Has(rb.RoleRef.Name) {
		return &ResourceInfo{Name: rb.Name, Reason: "RoleBinding references a non-existing ClusterRole"}
	}

	return nil
}

func processNamespaceRoleBindings(clientset kubernetes.Interface, namespace string, clusterRoleNames sets.Set[string], filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())
	roleBindingsList, err := listRoleBindings(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	roleNames, err := existingRoleNames(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	serviceAccountNames, err := existingServiceAccountNames(ctx, clientset, namespace)
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var unusedRoleBindingNames []ResourceInfo

	for i := range roleBindingsList.Items {
		rb := &roleBindingsList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(rb.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(rb, filterOpts); pass {
			continue
		}

		if CheckFinalizers(rb.Finalizers, rb.DeletionTimestamp) {
			unusedRoleBindingNames = append(unusedRoleBindingNames, ResourceInfo{Name: rb.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(rb) {
			unusedRoleBindingNames = append(unusedRoleBindingNames, ResourceInfo{Name: rb.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.RoleBindings.Match(rb.Name, rb.Namespace) {
			continue
		}

		roleReferenceIssue := validateRoleReference(*rb, roleNames, clusterRoleNames)
		if roleReferenceIssue != nil {
			unusedRoleBindingNames = append(unusedRoleBindingNames, *roleReferenceIssue)
			continue
		}

		if len(rb.Subjects) == 0 {
			unusedRoleBindingNames = append(unusedRoleBindingNames, ResourceInfo{Name: rb.Name, Reason: "RoleBinding has no subjects"})
			continue
		}

		serviceAccountSubjects := filterSubjects(rb.Subjects, "ServiceAccount")

		// If non-ServiceAccount subjects (Users or Groups) are present, assume they exist.
		if len(serviceAccountSubjects) != len(rb.Subjects) {
			continue
		}

		if !isUsingValidServiceAccount(ctx, clientset, namespace, serviceAccountSubjects, serviceAccountNames) {
			unusedRoleBindingNames = append(unusedRoleBindingNames, ResourceInfo{Name: rb.Name, Reason: "RoleBinding references a non-existing ServiceAccount"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedRoleBindingNames, err = DeleteResourceWithOptions(ctx, unusedRoleBindingNames, clientset, namespace, "RoleBinding", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete RoleBinding %s in namespace %s: %v\n", unusedRoleBindingNames, namespace, err)
		}
	}
	return unusedRoleBindingNames, nil
}

func GetUnusedRoleBindings(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	clusterRoleNames, err := existingClusterRoleNames(scanOpts.RequestContext(), clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceRoleBindings(clientset, namespace, clusterRoleNames, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["RoleBinding"] = diff
		case "resource":
			appendResources(resources, "RoleBinding", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
