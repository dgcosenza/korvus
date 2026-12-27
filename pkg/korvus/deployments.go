package korvus

import (
	_ "embed"
	"fmt"
	"os"

	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

//go:embed exceptions/deployments/deployments.json
var deploymentsConfig []byte

func processNamespaceDeployments(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	deploymentsList, err := listDeployments(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		return nil, err
	}

	var deploymentsWithoutReplicas []ResourceInfo

	for i := range deploymentsList.Items {
		deployment := &deploymentsList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(deployment.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(deployment, filterOpts); pass {
			continue
		}

		if CheckFinalizers(deployment.Finalizers, deployment.DeletionTimestamp) {
			deploymentsWithoutReplicas = append(deploymentsWithoutReplicas, ResourceInfo{Name: deployment.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(deployment) {
			deploymentsWithoutReplicas = append(deploymentsWithoutReplicas, ResourceInfo{Name: deployment.Name, Reason: "Marked with unused label"})
			continue
		}

		if exceptions.Deployments.Match(deployment.Name, namespace) {
			continue
		}

		if deployment.Spec.Replicas != nil && *deployment.Spec.Replicas == 0 {
			deploymentsWithoutReplicas = append(deploymentsWithoutReplicas, ResourceInfo{Name: deployment.Name, Reason: "Deployment has no replicas"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if deploymentsWithoutReplicas, err = DeleteResourceWithOptions(ctx, deploymentsWithoutReplicas, clientset, namespace, "Deployment", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete Deployment %s in namespace %s: %v\n", deploymentsWithoutReplicas, namespace, err)
		}
	}

	return deploymentsWithoutReplicas, nil
}

func GetUnusedDeployments(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceDeployments(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Deployment"] = diff
		case "resource":
			appendResources(resources, "Deployment", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
