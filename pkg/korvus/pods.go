package korvus

import (
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func isPodInCrashLoopBackOff(pod *corev1.Pod) bool {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason == "CrashLoopBackOff" {
			return true
		}
	}
	for _, cs := range pod.Status.InitContainerStatuses {
		if cs.State.Waiting != nil && cs.State.Waiting.Reason == "CrashLoopBackOff" {
			return true
		}
	}
	return pod.Status.Phase == corev1.PodFailed && pod.Status.Reason == "CrashLoopBackOff"
}

func processNamespacePods(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := filterOpts.RequestContext()
	podsList, err := listPods(ctx, clientset, namespace, filterOpts.IncludeLabels)
	if err != nil {
		return nil, err
	}

	var evictedPods []ResourceInfo

	for i := range podsList.Items {
		pod := &podsList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(pod.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(pod, filterOpts); pass {
			continue
		}

		if CheckFinalizers(pod.Finalizers, pod.DeletionTimestamp) {
			evictedPods = append(evictedPods, ResourceInfo{Name: pod.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(pod) {
			evictedPods = append(evictedPods, ResourceInfo{Name: pod.Name, Reason: "Marked with unused label"})
			continue
		}

		if pod.Status.Phase == corev1.PodFailed && pod.Status.Reason == "Evicted" {
			evictedPods = append(evictedPods, ResourceInfo{Name: pod.Name, Reason: "Pod is evicted"})
			continue
		}

		if isPodInCrashLoopBackOff(pod) {
			evictedPods = append(evictedPods, ResourceInfo{Name: pod.Name, Reason: "Pod is in CrashLoopBackOff"})
		}
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if evictedPods, err = DeleteResourceWithOptions(ctx, evictedPods, clientset, namespace, "Pod", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete Pod %s in namespace %s: %v\n", evictedPods, namespace, err)
		}
	}

	return evictedPods, nil
}

func GetUnusedPods(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespacePods(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["Pod"] = diff
		case "resource":
			appendResources(resources, "Pod", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
