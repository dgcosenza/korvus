package korvus

import (
	"context"
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

const (
	unusedLabelReason         = "Marked with unused label"
	noPodAppliedReason        = "NetworkPolicy applies to 0 pods"
	noPodAppliedByRulesReason = "NetworkPolicy Ingress and Egress rules apply to 0 pods"
)

func retrievePodsForSelector(ctx context.Context, clientset kubernetes.Interface, namespace string, selector *metav1.LabelSelector) ([]corev1.Pod, error) {
	labelSelector, err := metav1.LabelSelectorAsSelector(selector)
	if err != nil {
		return nil, err
	}
	podList, err := listPods(ctx, clientset, namespace, "")
	if err != nil {
		return nil, err
	}

	matched := make([]corev1.Pod, 0)
	for _, pod := range podList.Items {
		if labelSelector.Matches(labels.Set(pod.Labels)) {
			matched = append(matched, pod)
		}
	}
	return matched, nil
}

// effectivePolicyTypes implements Kubernetes default PolicyTypes semantics:
// when PolicyTypes is omitted, Ingress is always active, and Egress is active
// only if one or more Egress rules are present.
func effectivePolicyTypes(spec networkingv1.NetworkPolicySpec) (hasIngress, hasEgress bool) {
	if len(spec.PolicyTypes) > 0 {
		for _, pt := range spec.PolicyTypes {
			if pt == networkingv1.PolicyTypeIngress {
				hasIngress = true
			}
			if pt == networkingv1.PolicyTypeEgress {
				hasEgress = true
			}
		}
		return hasIngress, hasEgress
	}
	return true, len(spec.Egress) > 0
}

func isAnyPodMatchedInSources(ctx context.Context, clientset kubernetes.Interface, policyNamespace string, sources []networkingv1.NetworkPolicyPeer) (bool, error) {
	// If sources is empty or missing, the rule matches all pods.
	if len(sources) == 0 {
		return true, nil
	}

	for _, peer := range sources {
		if peer.IPBlock != nil {
			return true, nil
		}

		// Case 1: podSelector only -> matches pods ONLY in the NetworkPolicy's own namespace.
		if peer.PodSelector != nil && peer.NamespaceSelector == nil {
			pods, err := retrievePodsForSelector(ctx, clientset, policyNamespace, peer.PodSelector)
			if err != nil {
				return false, err
			}
			if len(pods) > 0 {
				return true, nil
			}
			continue
		}

		// Case 2 & 3: namespaceSelector is set (with or without podSelector).
		if peer.NamespaceSelector != nil {
			nsSelector, err := metav1.LabelSelectorAsSelector(peer.NamespaceSelector)
			if err != nil {
				return false, err
			}

			var podSelector labels.Selector
			if peer.PodSelector != nil {
				podSelector, err = metav1.LabelSelectorAsSelector(peer.PodSelector)
				if err != nil {
					return false, err
				}
			} else {
				podSelector = labels.Everything()
			}

			nsList, err := listNamespaces(ctx, clientset)
			if err != nil {
				return false, err
			}

			for _, ns := range nsList.Items {
				if !nsSelector.Matches(labels.Set(ns.Labels)) {
					continue
				}
				podList, err := listPods(ctx, clientset, ns.Name, "")
				if err != nil {
					return false, err
				}
				for _, pod := range podList.Items {
					if podSelector.Matches(labels.Set(pod.Labels)) {
						return true, nil
					}
				}
			}
		}
	}

	return false, nil
}

func isAnyIngressRuleUsed(ctx context.Context, clientset kubernetes.Interface, netpol networkingv1.NetworkPolicy) (bool, error) {
	hasIngress, _ := effectivePolicyTypes(netpol.Spec)
	// Deny-all ingress policy (empty ingress list with Ingress policy type active).
	if len(netpol.Spec.Ingress) == 0 && hasIngress {
		return true, nil
	}
	for _, ingressRule := range netpol.Spec.Ingress {
		podsMatched, err := isAnyPodMatchedInSources(ctx, clientset, netpol.Namespace, ingressRule.From)
		if err != nil {
			return false, err
		}
		if podsMatched {
			return true, nil
		}
	}
	return false, nil
}

func isAnyEgressRuleUsed(ctx context.Context, clientset kubernetes.Interface, netpol networkingv1.NetworkPolicy) (bool, error) {
	_, hasEgress := effectivePolicyTypes(netpol.Spec)
	// Deny-all egress policy (empty egress list with Egress policy type active).
	if len(netpol.Spec.Egress) == 0 && hasEgress {
		return true, nil
	}
	for _, egressRule := range netpol.Spec.Egress {
		podsMatched, err := isAnyPodMatchedInSources(ctx, clientset, netpol.Namespace, egressRule.To)
		if err != nil {
			return false, err
		}
		if podsMatched {
			return true, nil
		}
	}
	return false, nil
}

func processNamespaceNetworkPolicies(clientset kubernetes.Interface, namespace string, filterOpts *filters.Options, opts common.Opts) ([]ResourceInfo, error) {
	ctx := ensureContextCache(filterOpts.RequestContext())
	netpolList, err := clientset.NetworkingV1().NetworkPolicies(namespace).List(ctx, metav1.ListOptions{LabelSelector: filterOpts.IncludeLabels})
	if err != nil {
		return nil, err
	}

	var unusedNetpols []ResourceInfo

	for i := range netpolList.Items {
		netpol := &netpolList.Items[i]

		if filterOpts.IgnoreOwnerReferences && len(netpol.OwnerReferences) > 0 {
			continue
		}

		if pass, _ := filter.RunObject(netpol, filterOpts); pass {
			continue
		}

		if CheckFinalizers(netpol.Finalizers, netpol.DeletionTimestamp) {
			unusedNetpols = append(unusedNetpols, ResourceInfo{Name: netpol.Name, Reason: pendingDeletionReason})
			continue
		}

		if filters.IsMarkedUnused(netpol) {
			unusedNetpols = append(unusedNetpols, ResourceInfo{Name: netpol.Name, Reason: unusedLabelReason})
			continue
		}

		pods, err := retrievePodsForSelector(ctx, clientset, namespace, &netpol.Spec.PodSelector)
		if err != nil {
			return nil, err
		}

		if len(pods) == 0 {
			unusedNetpols = append(unusedNetpols, ResourceInfo{Name: netpol.Name, Reason: noPodAppliedReason})
			continue
		}

		if used, err := isAnyIngressRuleUsed(ctx, clientset, *netpol); err != nil {
			return nil, err
		} else if used {
			continue
		}

		if used, err := isAnyEgressRuleUsed(ctx, clientset, *netpol); err != nil {
			return nil, err
		} else if used {
			continue
		}

		unusedNetpols = append(unusedNetpols, ResourceInfo{Name: netpol.Name, Reason: noPodAppliedByRulesReason})
	}

	if opts.DeleteFlag {
		delOpts := DeleteOptions{NoInteractive: opts.NoInteractive, DryRun: opts.DryRun}
		if unusedNetpols, err = DeleteResourceWithOptions(ctx, unusedNetpols, clientset, namespace, "NetworkPolicy", delOpts); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to delete NetworkPolicy %s in namespace %s: %v\n", unusedNetpols, namespace, err)
		}
	}
	return unusedNetpols, nil
}

func GetUnusedNetworkPolicies(filterOpts *filters.Options, clientset kubernetes.Interface, outputFormat string, opts common.Opts) (string, error) {
	scanOpts, _ := withScanCache(filterOpts)
	namespaces, err := scanOpts.ResolveNamespaces(clientset)
	if err != nil {
		return "", err
	}

	resources := make(map[string]map[string][]ResourceInfo)
	for _, namespace := range namespaces {
		diff, err := processNamespaceNetworkPolicies(clientset, namespace, scanOpts, opts)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to process namespace %s: %v\n", namespace, err)
			continue
		}
		switch opts.GroupBy {
		case "namespace":
			resources[namespace] = make(map[string][]ResourceInfo)
			resources[namespace]["NetworkPolicy"] = diff
		case "resource":
			appendResources(resources, "NetworkPolicy", namespace, diff)
		}
	}

	return formatUnusedResources(scanOpts.RequestContext(), resources, outputFormat, opts)
}
