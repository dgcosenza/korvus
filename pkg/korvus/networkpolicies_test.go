package korvus

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func createTestNetworkPolicies(t *testing.T) *fake.Clientset {
	clientset := fake.NewClientset()

	testNamespace2 := "another-namespace"
	namespaces := []struct {
		name   string
		labels map[string]string
	}{
		{name: testNamespace, labels: map[string]string{"env": "prod"}},
		{name: testNamespace2, labels: map[string]string{"env": "staging"}},
	}

	for _, ns := range namespaces {
		_, err := clientset.CoreV1().Namespaces().Create(context.TODO(), &corev1.Namespace{
			ObjectMeta: v1.ObjectMeta{Name: ns.name, Labels: ns.labels},
		}, v1.CreateOptions{})
		if err != nil {
			t.Fatalf("Error creating namespace %s: %v", ns.name, err)
		}
	}

	podLabels1 := map[string]string{
		"app.kubernetes.io/name":    "my-app",
		"app.kubernetes.io/version": "v1",
		"product.my-org/name":       "my-app",
	}
	podLabels2 := map[string]string{"app.kubernetes.io/version": "v2"}

	pods := []*corev1.Pod{
		CreateTestPod(testNamespace, "pod-1", "", nil, podLabels1),
		CreateTestPod(testNamespace, "pod-2", "", nil, AppLabels),
		CreateTestPod(testNamespace2, "pod-1", "", nil, podLabels2),
		CreateTestPod(testNamespace2, "pod-2", "", nil, AppLabels),
	}

	for _, pod := range pods {
		_, err := clientset.CoreV1().Pods(pod.Namespace).Create(context.TODO(), pod, v1.CreateOptions{})
		if err != nil {
			t.Fatalf("Error creating fake pod: %v", err)
		}
	}

	netpols := []*networkingv1.NetworkPolicy{
		// with kor labels
		CreateTestNetworkPolicy("netpol-1", testNamespace, UsedLabels, v1.LabelSelector{}, nil, nil),
		CreateTestNetworkPolicy("netpol-2", testNamespace, UnusedLabels, v1.LabelSelector{}, nil, nil),

		// with pod selectors: no pods are selected in testNamespace
		CreateTestNetworkPolicy("netpol-3", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels2), nil, nil),

		// deny-all ingress
		CreateTestNetworkPolicy("netpol-4", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), nil, nil),
		// allow-all ingress
		CreateTestNetworkPolicy("netpol-5", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), []networkingv1.NetworkPolicyIngressRule{{}}, nil),
		// podSelector-only matches pods ONLY in testNamespace; podLabels2 only exists in another-namespace -> UNUSED
		CreateTestNetworkPolicy("netpol-6", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), []networkingv1.NetworkPolicyIngressRule{{
			From: []networkingv1.NetworkPolicyPeer{
				{
					PodSelector: &v1.LabelSelector{
						MatchLabels: podLabels2,
					},
				},
			},
		}}, nil),
		// ingress matches 0 pods
		CreateTestNetworkPolicy("netpol-7", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), []networkingv1.NetworkPolicyIngressRule{{
			From: []networkingv1.NetworkPolicyPeer{
				{
					PodSelector: &v1.LabelSelector{
						MatchLabels: map[string]string{"product.my-org/name": "unknown"},
					},
				},
			},
		}}, nil),
		// with ipBlock
		CreateTestNetworkPolicy("netpol-8", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), []networkingv1.NetworkPolicyIngressRule{{
			From: []networkingv1.NetworkPolicyPeer{
				{
					IPBlock: &networkingv1.IPBlock{
						CIDR: "172.17.0.0/16",
					},
				},
			},
		}}, nil),
	}

	netpol9 := CreateTestNetworkPolicy("netpol-9", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), nil, []networkingv1.NetworkPolicyEgressRule{{
		To: []networkingv1.NetworkPolicyPeer{
			{
				PodSelector: &v1.LabelSelector{
					MatchLabels: map[string]string{"product.my-org/name": "unknown"},
				},
			},
		},
	}}) // egress only - matches 0 pods
	netpol9.Spec.PolicyTypes = []networkingv1.PolicyType{networkingv1.PolicyTypeEgress}
	netpols = append(netpols, netpol9)

	// netpol-10: podSelector + namespaceSelector matching another-namespace -> USED
	netpol10 := CreateTestNetworkPolicy("netpol-10", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), []networkingv1.NetworkPolicyIngressRule{{
		From: []networkingv1.NetworkPolicyPeer{
			{
				NamespaceSelector: &v1.LabelSelector{MatchLabels: map[string]string{"env": "staging"}},
				PodSelector:       &v1.LabelSelector{MatchLabels: podLabels2},
			},
		},
	}}, nil)
	netpols = append(netpols, netpol10)

	// netpol-11: omitted PolicyTypes with empty ingress -> K8s default deny-all ingress -> USED
	netpol11 := &networkingv1.NetworkPolicy{
		ObjectMeta: v1.ObjectMeta{
			Name:      "netpol-11",
			Namespace: testNamespace,
		},
		Spec: networkingv1.NetworkPolicySpec{
			PodSelector: *v1.SetAsLabelSelector(podLabels1),
		},
	}
	netpols = append(netpols, netpol11)

	// netpol-12: namespaceSelector-only matching another-namespace -> USED
	netpol12 := CreateTestNetworkPolicy("netpol-12", testNamespace, AppLabels, *v1.SetAsLabelSelector(podLabels1), []networkingv1.NetworkPolicyIngressRule{{
		From: []networkingv1.NetworkPolicyPeer{
			{
				NamespaceSelector: &v1.LabelSelector{MatchLabels: map[string]string{"env": "staging"}},
			},
		},
	}}, nil)
	netpols = append(netpols, netpol12)

	for _, netpol := range netpols {
		_, err := clientset.NetworkingV1().NetworkPolicies(netpol.Namespace).Create(context.TODO(), netpol, v1.CreateOptions{})
		if err != nil {
			t.Fatalf("Error creating fake networkpolicy: %v", err)
		}
	}

	return clientset
}

func createTestNetworkPoliciesWithOwnerReferences(t *testing.T) *fake.Clientset {
	clientset := fake.NewClientset()

	_, err := clientset.CoreV1().Namespaces().Create(context.TODO(), &corev1.Namespace{
		ObjectMeta: v1.ObjectMeta{Name: testNamespace},
	}, v1.CreateOptions{})
	if err != nil {
		t.Fatalf("Error creating namespace %s: %v", testNamespace, err)
	}

	netpolWithOwner := CreateTestNetworkPolicy("netpol-with-owner", testNamespace, map[string]string{"kor/used": "false"}, v1.LabelSelector{}, nil, nil)
	netpolWithOwner.OwnerReferences = []v1.OwnerReference{
		{
			APIVersion: "networking.k8s.io/v1",
			Kind:       "NetworkPolicy",
			Name:       "parent-netpol",
			UID:        "test-uid",
		},
	}
	_, err = clientset.NetworkingV1().NetworkPolicies(testNamespace).Create(context.TODO(), netpolWithOwner, v1.CreateOptions{})
	if err != nil {
		t.Fatalf("Error creating fake NetworkPolicy with ownerReferences: %v", err)
	}

	netpolWithoutOwner := CreateTestNetworkPolicy("netpol-without-owner", testNamespace, map[string]string{"kor/used": "false"}, v1.LabelSelector{}, nil, nil)
	_, err = clientset.NetworkingV1().NetworkPolicies(testNamespace).Create(context.TODO(), netpolWithoutOwner, v1.CreateOptions{})
	if err != nil {
		t.Fatalf("Error creating fake NetworkPolicy without ownerReferences: %v", err)
	}

	return clientset
}

func TestRetrievePodsForSelector(t *testing.T) {
	clientset := createTestNetworkPolicies(t)

	selector := &v1.LabelSelector{
		MatchLabels: map[string]string{
			"app.kubernetes.io/version": "v1",
		},
	}
	pods, err := retrievePodsForSelector(context.Background(), clientset, testNamespace, selector)
	if err != nil {
		t.Errorf("Error retrieving pods for selector %v: %v", selector, err)
	}

	expectedPods := []string{"pod-1"}
	if len(pods) != len(expectedPods) {
		t.Errorf("Expected %d pods, got %d", len(expectedPods), len(pods))
	}
	for i, pod := range pods {
		if pod.Name != expectedPods[i] {
			t.Errorf("Expected pod %s, got %v", expectedPods[i], pod)
		}
	}
}

func TestIsAnyPodMatchedInSources(t *testing.T) {
	clientset := createTestNetworkPolicies(t)

	sources := []networkingv1.NetworkPolicyPeer{
		{
			PodSelector: &v1.LabelSelector{
				MatchLabels: map[string]string{
					"app.kubernetes.io/version": "v1",
				},
			},
		},
	}

	matched, err := isAnyPodMatchedInSources(context.Background(), clientset, testNamespace, sources)
	if err != nil {
		t.Errorf("Error checking if sources match any pods: %v", err)
	}
	if !matched {
		t.Error("Expected matching pods in same namespace, got none")
	}

	// Same podSelector-only peer in another-namespace must NOT match pod-1 in testNamespace.
	matchedOther, err := isAnyPodMatchedInSources(context.Background(), clientset, "another-namespace", sources)
	if err != nil {
		t.Errorf("Error checking cross-namespace peer isolation: %v", err)
	}
	if matchedOther {
		t.Error("Expected podSelector-only peer NOT to match pods in another namespace")
	}
}

func TestIsAnyIngressRuleUsed(t *testing.T) {
	clientset := createTestNetworkPolicies(t)

	netpol := CreateTestNetworkPolicy("netpol-0", testNamespace, AppLabels, v1.LabelSelector{}, nil, nil)
	used, err := isAnyIngressRuleUsed(context.Background(), clientset, *netpol)
	if err != nil {
		t.Errorf("Error checking if any ingress rule is used: %v", err)
	}
	if !used {
		t.Error("Expected ingress rules in use, got none")
	}

	// Omitted PolicyTypes with empty Ingress defaults to Ingress deny-all per K8s spec.
	defaultDeny := networkingv1.NetworkPolicy{
		ObjectMeta: v1.ObjectMeta{Name: "default-deny", Namespace: testNamespace},
		Spec:       networkingv1.NetworkPolicySpec{},
	}
	used, err = isAnyIngressRuleUsed(context.Background(), clientset, defaultDeny)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if !used {
		t.Error("Expected empty ingress with omitted PolicyTypes to be treated as deny-all ingress (in use)")
	}
}

func TestIsAnyEgressRuleUsed(t *testing.T) {
	clientset := createTestNetworkPolicies(t)

	netpol := CreateTestNetworkPolicy("netpol-0", testNamespace, AppLabels, v1.LabelSelector{}, nil, nil)
	used, err := isAnyEgressRuleUsed(context.Background(), clientset, *netpol)
	if err != nil {
		t.Errorf("Error checking if any egress rule is used: %v", err)
	}
	if used {
		t.Error("Expected egress rules not in use, got used rules")
	}
}

func TestProcessNamespaceNetworkPolicies(t *testing.T) {
	clientset := createTestNetworkPolicies(t)

	unusedNetpols, err := processNamespaceNetworkPolicies(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	expectedUnusedNetpols := []string{
		"netpol-2",
		"netpol-3",
		"netpol-6",
		"netpol-7",
		"netpol-9",
	}

	if len(unusedNetpols) != len(expectedUnusedNetpols) {
		t.Fatalf("Expected %d unused networkpolicies (%v), got %d (%v)", len(expectedUnusedNetpols), expectedUnusedNetpols, len(unusedNetpols), unusedNetpols)
	}

	for i, netpol := range unusedNetpols {
		if netpol.Name != expectedUnusedNetpols[i] {
			t.Errorf("Expected unused networkpolicy %s, got %s", expectedUnusedNetpols[i], netpol)
		}
	}
}

func TestProcessNamespaceNetworkPoliciesWithOwnerReferences(t *testing.T) {
	clientset := createTestNetworkPoliciesWithOwnerReferences(t)

	unusedNetpols, err := processNamespaceNetworkPolicies(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if len(unusedNetpols) != 2 {
		t.Errorf("Expected 2 unused NetworkPolicies, got %d", len(unusedNetpols))
	}

	unusedNetpols, err = processNamespaceNetworkPolicies(clientset, testNamespace, &filters.Options{IgnoreOwnerReferences: true}, common.Opts{})
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
	if len(unusedNetpols) != 1 {
		t.Errorf("Expected 1 unused NetworkPolicy when ignoring ownerReferences, got %d", len(unusedNetpols))
	}
	if unusedNetpols[0].Name != "netpol-without-owner" {
		t.Errorf("Expected 'netpol-without-owner', got %s", unusedNetpols[0].Name)
	}
}

func TestGetUnusedNetworkPolicies(t *testing.T) {
	clientset := createTestNetworkPolicies(t)

	opts := common.Opts{
		NoInteractive: true,
		GroupBy:       "namespace",
	}

	output, err := GetUnusedNetworkPolicies(&filters.Options{}, clientset, "json", opts)
	if err != nil {
		t.Fatalf("Error calling GetUnusedNetworkPolicies: %v", err)
	}

	expectedOutput := map[string]map[string][]string{
		testNamespace: {
			"NetworkPolicy": {
				"netpol-2",
				"netpol-3",
				"netpol-6",
				"netpol-7",
				"netpol-9",
			},
		},
	}

	var actualOutput map[string]map[string][]string
	if err := json.Unmarshal([]byte(output), &actualOutput); err != nil {
		t.Fatalf("Error unmarshaling actual output: %v", err)
	}

	if !reflect.DeepEqual(expectedOutput, actualOutput) {
		t.Errorf("Expected output does not match actual output\nExpected: %v\nActual: %v", expectedOutput, actualOutput)
	}
}
