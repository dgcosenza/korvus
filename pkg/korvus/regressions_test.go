package korvus

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jarcoal/httpmock"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apiextensionsv1 "k8s.io/apiextensions-api/pkg/apis/apiextensions/v1"
	apiextensionsfake "k8s.io/apiextensions-api/pkg/client/clientset/clientset/fake"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	clienttesting "k8s.io/client-go/testing"
	"sigs.k8s.io/yaml"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func TestUsageOverrideKorvusAndLegacyLabelsAnnotations(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		// Used via korvus/used label
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "cm-korvus-label-used", Namespace: testNamespace, Labels: map[string]string{"korvus/used": "true"}}},
		// Used via korvus/used annotation
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "cm-korvus-ann-used", Namespace: testNamespace, Annotations: map[string]string{"korvus/used": "true"}}},
		// Used via legacy kor/used annotation
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "cm-legacy-ann-used", Namespace: testNamespace, Annotations: map[string]string{"kor/used": "true"}}},
		// Forced unused via korvus/used annotation even though mounted by pod
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "cm-korvus-ann-unused", Namespace: testNamespace, Annotations: map[string]string{"korvus/used": "false"}}},
		// Precedence: korvus/used label=false overrides legacy kor/used label=true
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "cm-precedence-unused", Namespace: testNamespace, Labels: map[string]string{"korvus/used": "false", "kor/used": "true"}}},
		// Precedence: korvus/used annotation=true overrides legacy kor/used label=false
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "cm-precedence-used", Namespace: testNamespace, Labels: map[string]string{"kor/used": "false"}, Annotations: map[string]string{"korvus/used": "true"}}},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "pod-1", Namespace: testNamespace},
			Spec: corev1.PodSpec{
				Volumes: []corev1.Volume{
					{Name: "v1", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: "cm-korvus-ann-unused"}}}},
				},
			},
		},
	)

	unused, err := processNamespaceCM(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := make([]string, 0, len(unused))
	for _, u := range unused {
		got = append(got, u.Name)
	}
	slices.Sort(got)
	want := []string{"cm-korvus-ann-unused", "cm-precedence-unused"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected unused ConfigMaps %v, got %v", want, got)
	}
}

func TestNilReplicasNoPanic(t *testing.T) {
	zero := int32(0)
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "deploy-nil-replicas", Namespace: testNamespace}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "deploy-zero-replicas", Namespace: testNamespace}, Spec: appsv1.DeploymentSpec{Replicas: &zero}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "sts-nil-replicas", Namespace: testNamespace}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "sts-zero-replicas", Namespace: testNamespace}, Spec: appsv1.StatefulSetSpec{Replicas: &zero}},
		&appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs-nil-replicas", Namespace: testNamespace}},
		&appsv1.ReplicaSet{ObjectMeta: metav1.ObjectMeta{Name: "rs-zero-replicas", Namespace: testNamespace}, Spec: appsv1.ReplicaSetSpec{Replicas: &zero}},
	)

	deploys, err := processNamespaceDeployments(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("deployments error: %v", err)
	}
	if len(deploys) != 1 || deploys[0].Name != "deploy-zero-replicas" {
		t.Fatalf("expected only deploy-zero-replicas, got %v", deploys)
	}

	stss, err := processNamespaceStatefulSets(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("statefulsets error: %v", err)
	}
	if len(stss) != 1 || stss[0].Name != "sts-zero-replicas" {
		t.Fatalf("expected only sts-zero-replicas, got %v", stss)
	}

	rss, err := processNamespaceReplicaSets(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("replicasets error: %v", err)
	}
	if len(rss) != 1 || rss[0].Name != "rs-zero-replicas" {
		t.Fatalf("expected only rs-zero-replicas, got %v", rss)
	}
}

func TestDeploymentAndStatefulSetExceptions(t *testing.T) {
	zero := int32(0)
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "gmp-system"}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "rule-evaluator", Namespace: "gmp-system"}, Spec: appsv1.DeploymentSpec{Replicas: &zero}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "orphan-deploy", Namespace: "gmp-system"}, Spec: appsv1.DeploymentSpec{Replicas: &zero}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "alertmanager", Namespace: "gmp-system"}, Spec: appsv1.StatefulSetSpec{Replicas: &zero}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "orphan-sts", Namespace: "gmp-system"}, Spec: appsv1.StatefulSetSpec{Replicas: &zero}},
	)

	deploys, err := processNamespaceDeployments(clientset, "gmp-system", &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("deployments error: %v", err)
	}
	if len(deploys) != 1 || deploys[0].Name != "orphan-deploy" {
		t.Fatalf("expected gmp-system/rule-evaluator excluded and orphan-deploy reported, got %v", deploys)
	}

	stss, err := processNamespaceStatefulSets(clientset, "gmp-system", &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("statefulsets error: %v", err)
	}
	if len(stss) != 1 || stss[0].Name != "orphan-sts" {
		t.Fatalf("expected gmp-system/alertmanager excluded and orphan-sts reported, got %v", stss)
	}
}

func TestAnchoredExceptionRegexes(t *testing.T) {
	exceptions, err := loadBuiltinExceptions()
	if err != nil {
		t.Fatalf("failed loading builtin exceptions: %v", err)
	}

	if !exceptions.ServiceAccounts.Match("default", "app-ns") {
		t.Error("expected ServiceAccount default to be excluded")
	}
	if exceptions.ServiceAccounts.Match("my-default-app", "app-ns") {
		t.Error("expected ServiceAccount my-default-app NOT to be excluded")
	}

	if !exceptions.RoleBindings.Match("system:extension-apiserver-authentication-reader", "kube-system") {
		t.Error("expected kube-system system:* RoleBinding to be excluded")
	}
	if !exceptions.RoleBindings.Match("system:controller:bootstrap-signer", "kube-system") {
		t.Error("expected kube-system system:controller:* RoleBinding to be excluded")
	}
	if exceptions.RoleBindings.Match("custom-system:rb", "kube-system") {
		t.Error("expected custom-system:rb NOT to be excluded")
	}

	if !exceptions.ConfigMaps.Match("kube-root-ca.crt", "any-ns") {
		t.Error("expected kube-root-ca.crt to be excluded")
	}
	if exceptions.ConfigMaps.Match("my-kube-root-ca.crt", "any-ns") {
		t.Error("expected my-kube-root-ca.crt NOT to be excluded")
	}

	if !exceptions.Secrets.Match("bootstrap-token-abcdef", "kube-system") {
		t.Error("expected bootstrap-token-abcdef to be excluded")
	}
	if exceptions.Secrets.Match("my-bootstrap-token-abcdef", "kube-system") {
		t.Error("expected my-bootstrap-token-abcdef NOT to be excluded")
	}
}

func TestPodCrashLoopBackOffDetection(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "app-crashloop", Namespace: testNamespace},
			Status: corev1.PodStatus{
				Phase: corev1.PodRunning,
				ContainerStatuses: []corev1.ContainerStatus{
					{Name: "app", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "init-crashloop", Namespace: testNamespace},
			Status: corev1.PodStatus{
				Phase: corev1.PodPending,
				InitContainerStatuses: []corev1.ContainerStatus{
					{Name: "init", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}},
				},
			},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "healthy-pod", Namespace: testNamespace},
			Status:     corev1.PodStatus{Phase: corev1.PodRunning},
		},
	)

	unused, err := processNamespacePods(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := []string{}
	for _, p := range unused {
		got = append(got, p.Name)
	}
	slices.Sort(got)
	want := []string{"app-crashloop", "init-crashloop"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected CrashLoopBackOff pods %v, got %v", want, got)
	}
}

func TestJobConditionStatusMustBeTrue(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		// Resumed job: JobSuspended condition has Status=False -> NOT unused!
		CreateTestJob(testNamespace, "resumed-job", &batchv1.JobStatus{
			Active: 1,
			Conditions: []batchv1.JobCondition{
				{Type: batchv1.JobSuspended, Status: corev1.ConditionFalse, Reason: "JobResumed", Message: "Job resumed"},
			},
		}, AppLabels),
		// Job with Failed condition Status=False -> NOT unused!
		CreateTestJob(testNamespace, "not-failed-job", &batchv1.JobStatus{
			Active: 1,
			Conditions: []batchv1.JobCondition{
				{Type: batchv1.JobFailed, Status: corev1.ConditionFalse, Reason: "BackoffLimitExceeded", Message: "Recovered"},
			},
		}, AppLabels),
		// Suspended job with Status=True -> unused!
		CreateTestJob(testNamespace, "suspended-job", &batchv1.JobStatus{
			Conditions: []batchv1.JobCondition{
				{Type: batchv1.JobSuspended, Status: corev1.ConditionTrue, Reason: "JobSuspended", Message: "Job suspended"},
			},
		}, AppLabels),
	)

	unused, err := processNamespaceJobs(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(unused) != 1 || unused[0].Name != "suspended-job" {
		t.Fatalf("expected only suspended-job, got %v", unused)
	}
}

func TestServiceAccountNamespaceScopingAndUsedBinding(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-target"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-other"}},
		CreateTestServiceAccount("ns-target", "sa-only-bound-in-other-crb", nil),
		CreateTestServiceAccount("ns-target", "sa-only-bound-in-other-rb", nil),
		CreateTestServiceAccount("ns-target", "sa-implicit-ns-rb", nil),
		CreateTestServiceAccount("ns-target", "sa-used-binding", nil),
		CreateTestServiceAccount("ns-target", "sa-used-crb", nil),
		// CRB points to ns-other/sa-only-bound-in-other-crb, NOT ns-target!
		&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "crb-other"},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "sa-only-bound-in-other-crb", Namespace: "ns-other"}},
		},
		// CRB labeled kor/used=true pointing to ns-target/sa-used-crb MUST mark it used!
		&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "crb-labeled-used", Labels: map[string]string{"kor/used": "true"}},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "sa-used-crb", Namespace: "ns-target"}},
		},
		// RB in ns-target pointing to ns-other/sa-only-bound-in-other-rb must NOT mark ns-target SA used!
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "rb-other-subject", Namespace: "ns-target"},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "sa-only-bound-in-other-rb", Namespace: "ns-other"}},
		},
		// RB in ns-target with empty subject.Namespace defaults to rb.Namespace (ns-target).
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "rb-implicit-ns", Namespace: "ns-target"},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "sa-implicit-ns-rb"}},
		},
		// RB labeled korvus/used=true MUST still mark its subject SA as used!
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "rb-labeled-used", Namespace: "ns-target", Labels: map[string]string{"korvus/used": "true"}},
			Subjects:   []rbacv1.Subject{{Kind: "ServiceAccount", Name: "sa-used-binding", Namespace: "ns-target"}},
		},
	)

	unused, err := processNamespaceSA(clientset, "ns-target", &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := []string{}
	for _, sa := range unused {
		got = append(got, sa.Name)
	}
	slices.Sort(got)
	want := []string{"sa-only-bound-in-other-crb", "sa-only-bound-in-other-rb"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected unused SAs %v, got %v", want, got)
	}
}

func TestRolesAndClusterRolesKindVerificationAndTransitiveAggregation(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		// Role and ClusterRole sharing the same name "shared-name".
		CreateTestRole(testNamespace, "shared-name", nil),
		CreateTestClusterRole("shared-name", nil),
		CreateTestClusterRole("unused-cr", nil),
		// RoleBinding references ClusterRole "shared-name", NOT Role "shared-name"!
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "rb-to-cr", Namespace: testNamespace},
			RoleRef:    rbacv1.RoleRef{Kind: "ClusterRole", Name: "shared-name"},
		},
		// RoleBinding references Role "only-role-name" (so ClusterRole "only-role-name" stays unused).
		CreateTestRole(testNamespace, "only-role-name", nil),
		CreateTestClusterRole("only-role-name", nil),
		&rbacv1.RoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "rb-to-role", Namespace: testNamespace},
			RoleRef:    rbacv1.RoleRef{Kind: "Role", Name: "only-role-name"},
		},
		// 3-hop transitive AggregationRule: root -> mid (MatchLabels AND) -> leaf (MatchExpressions In).
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: "agg-root"},
			AggregationRule: &rbacv1.AggregationRule{
				ClusterRoleSelectors: []metav1.LabelSelector{
					{MatchLabels: map[string]string{"tier": "mid", "enabled": "true"}},
				},
			},
		},
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: "agg-mid", Labels: map[string]string{"tier": "mid", "enabled": "true"}},
			AggregationRule: &rbacv1.AggregationRule{
				ClusterRoleSelectors: []metav1.LabelSelector{
					{
						MatchExpressions: []metav1.LabelSelectorRequirement{
							{Key: "component", Operator: metav1.LabelSelectorOpIn, Values: []string{"leaf"}},
						},
					},
				},
			},
		},
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: "agg-leaf", Labels: map[string]string{"component": "leaf"}},
		},
		// Partial label match (missing enabled=true) must NOT match agg-root's AND selector!
		&rbacv1.ClusterRole{
			ObjectMeta: metav1.ObjectMeta{Name: "agg-partial-miss", Labels: map[string]string{"tier": "mid"}},
		},
		&rbacv1.ClusterRoleBinding{
			ObjectMeta: metav1.ObjectMeta{Name: "crb-agg-root"},
			RoleRef:    rbacv1.RoleRef{Kind: "ClusterRole", Name: "agg-root"},
		},
	)

	unusedRoles, err := processNamespaceRoles(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("unexpected roles error: %v", err)
	}
	if len(unusedRoles) != 1 || unusedRoles[0].Name != "shared-name" {
		t.Fatalf("expected only Role shared-name unused, got %v", unusedRoles)
	}
	if unusedRoles[0].Reason != "Role is not used in any RoleBinding" {
		t.Fatalf("unexpected Role reason: %q", unusedRoles[0].Reason)
	}

	unusedCRs, err := processClusterRoles(clientset, &filters.Options{})
	if err != nil {
		t.Fatalf("unexpected clusterroles error: %v", err)
	}
	gotCRs := []string{}
	for _, cr := range unusedCRs {
		gotCRs = append(gotCRs, cr.Name)
	}
	slices.Sort(gotCRs)
	wantCRs := []string{"agg-partial-miss", "only-role-name", "unused-cr"}
	if !slices.Equal(gotCRs, wantCRs) {
		t.Fatalf("expected unused ClusterRoles %v, got %v", wantCRs, gotCRs)
	}
}

func TestPDBMatchExpressionsSelector(t *testing.T) {
	pod := CreateTestPod(testNamespace, "running-pod", "", nil, map[string]string{"app": "web"})
	pod.Status.Phase = corev1.PodRunning

	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		pod,
		&policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{Name: "pdb-expr-match", Namespace: testNamespace},
			Spec: policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchExpressions: []metav1.LabelSelectorRequirement{
						{Key: "app", Operator: metav1.LabelSelectorOpIn, Values: []string{"web", "api"}},
					},
				},
			},
		},
		&policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{Name: "pdb-expr-miss", Namespace: testNamespace},
			Spec: policyv1.PodDisruptionBudgetSpec{
				Selector: &metav1.LabelSelector{
					MatchExpressions: []metav1.LabelSelectorRequirement{
						{Key: "app", Operator: metav1.LabelSelectorOpIn, Values: []string{"worker"}},
					},
				},
			},
		},
	)

	unused, err := processNamespacePdbs(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(unused) != 1 || unused[0].Name != "pdb-expr-miss" {
		t.Fatalf("expected only pdb-expr-miss to be unused, got %v", unused)
	}
}

func TestCRDFilterOptsLimit1AndForbiddenSafety(t *testing.T) {
	crdIncluded := &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "widgets.example.com", Labels: map[string]string{"team": "a"}},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "example.com",
			Names: apiextensionsv1.CustomResourceDefinitionNames{Plural: "widgets", Kind: "Widget"},
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{
				{Name: "v1", Served: true, Storage: true},
			},
		},
	}
	crdExcluded := &apiextensionsv1.CustomResourceDefinition{
		ObjectMeta: metav1.ObjectMeta{Name: "gadgets.example.com", Labels: map[string]string{"team": "b"}},
		Spec: apiextensionsv1.CustomResourceDefinitionSpec{
			Group: "example.com",
			Names: apiextensionsv1.CustomResourceDefinitionNames{Plural: "gadgets", Kind: "Gadget"},
			Versions: []apiextensionsv1.CustomResourceDefinitionVersion{
				{Name: "v1", Served: true, Storage: true},
			},
		},
	}

	apiExtClient := apiextensionsfake.NewClientset(crdIncluded, crdExcluded)
	// 1. Verify GetUnusedCrds honors filterOpts (IncludeLabels="team=a") and probes
	// CR instances over the wire with ?limit=1 and no labelSelector.
	var seenLimit string
	var seenLabelSelector string
	probeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenLimit = r.URL.Query().Get("limit")
		seenLabelSelector = r.URL.Query().Get("labelSelector")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"apiVersion":"example.com/v1","kind":"WidgetList","items":[]}`))
	}))
	defer probeServer.Close()

	realDynClient, err := dynamic.NewForConfig(&rest.Config{Host: probeServer.URL})
	if err != nil {
		t.Fatalf("failed creating dynamic client: %v", err)
	}

	output, err := GetUnusedCrds(&filters.Options{IncludeLabels: "team=a"}, apiExtClient, realDynClient, "json", common.Opts{GroupBy: "namespace"})
	if err != nil {
		t.Fatalf("GetUnusedCrds error: %v", err)
	}
	var parsed map[string]map[string][]string
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if !slices.Equal(parsed[""]["Crd"], []string{"widgets.example.com"}) {
		t.Fatalf("expected only widgets.example.com, got %v", parsed)
	}
	if seenLimit != "1" {
		t.Errorf("expected dynamic list probe limit=1, got %q", seenLimit)
	}
	if seenLabelSelector != "" {
		t.Errorf("expected dynamic list probe without IncludeLabels selector, got %q", seenLabelSelector)
	}

	// 2. Forbidden error during dynamic list probe must conservatively assume CRD is in use.
	dynScheme := runtime.NewScheme()
	gvrMap := map[schema.GroupVersionResource]string{
		{Group: "example.com", Version: "v1", Resource: "widgets"}: "WidgetList",
		{Group: "example.com", Version: "v1", Resource: "gadgets"}: "GadgetList",
	}
	dynClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(dynScheme, gvrMap)
	dynClient.PrependReactor("list", "widgets", func(action clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Group: "example.com", Resource: "widgets"}, "", errors.New("denied"))
	})
	unused, err := processCrds(apiExtClient, dynClient, &filters.Options{IncludeLabels: "team=a"})
	if err != nil {
		t.Fatalf("unexpected error on Forbidden probe: %v", err)
	}
	if len(unused) != 0 {
		t.Fatalf("expected CRD to be assumed in use on Forbidden error, got %v", unused)
	}
}

func TestIngressEmptySpecIsUnused(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: testNamespace}},
		&networkingv1.Ingress{
			ObjectMeta: metav1.ObjectMeta{Name: "empty-ingress", Namespace: testNamespace},
			Spec:       networkingv1.IngressSpec{},
		},
		&networkingv1.Ingress{
			ObjectMeta: metav1.ObjectMeta{Name: "host-only-ingress", Namespace: testNamespace},
			Spec: networkingv1.IngressSpec{
				Rules: []networkingv1.IngressRule{{Host: "example.com"}},
			},
		},
	)

	unused, err := processNamespaceIngresses(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := []string{}
	for _, ing := range unused {
		got = append(got, ing.Name)
	}
	slices.Sort(got)
	want := []string{"empty-ingress", "host-only-ingress"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected empty-spec ingresses %v to be unused, got %v", want, got)
	}
}

func TestStorageClassDefaultAnnotations(t *testing.T) {
	scGA := CreateTestStorageClass("default-ga", "csi.example.com")
	scGA.Annotations = map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}

	scBeta := CreateTestStorageClass("default-beta", "csi.example.com")
	scBeta.Annotations = map[string]string{"storageclass.beta.kubernetes.io/is-default-class": "true"}

	scDefaultForcedUnused := CreateTestStorageClass("default-forced-unused", "csi.example.com")
	scDefaultForcedUnused.Annotations = map[string]string{"storageclass.kubernetes.io/is-default-class": "true"}
	scDefaultForcedUnused.Labels = map[string]string{"korvus/used": "false"}

	scRegularUnused := CreateTestStorageClass("regular-unused", "csi.example.com")

	clientset := fake.NewClientset(scGA, scBeta, scDefaultForcedUnused, scRegularUnused)

	unused, err := processStorageClasses(clientset, &filters.Options{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := []string{}
	for _, sc := range unused {
		got = append(got, sc.Name)
	}
	slices.Sort(got)
	want := []string{"default-forced-unused", "regular-unused"}
	if !slices.Equal(got, want) {
		t.Fatalf("expected unused StorageClasses %v, got %v", want, got)
	}
}

func TestDeleteDryRunEmptyStdinAndRBACErrorRetention(t *testing.T) {
	// 1. Dry-run performs zero mutations and preserves entries.
	clientset := fake.NewClientset(CreateTestConfigmap(testNamespace, "cm-dry", AppLabels))
	diff := []ResourceInfo{{Name: "cm-dry", Reason: "unused"}}
	res, err := DeleteResourceWithOptions(context.Background(), diff, clientset, testNamespace, "ConfigMap", DeleteOptions{NoInteractive: true, DryRun: true})
	if err != nil {
		t.Fatalf("dry-run error: %v", err)
	}
	if !slices.Equal(res, diff) {
		t.Fatalf("expected dry-run to preserve entries %v, got %v", diff, res)
	}
	assertNoMutation(t, clientset)

	// 2. Empty newline / EOF defaults safely to No.
	clientset2 := fake.NewClientset(CreateTestConfigmap(testNamespace, "cm-eof", AppLabels))
	var res2 []ResourceInfo
	withStdin(t, "\n\n", func() {
		res2, err = DeleteResourceWithOptions(context.Background(), []ResourceInfo{{Name: "cm-eof", Reason: "unused"}}, clientset2, testNamespace, "ConfigMap", DeleteOptions{NoInteractive: false})
	})
	if err != nil {
		t.Fatalf("unexpected error on empty confirmation: %v", err)
	}
	if len(res2) != 1 || res2[0].Name != "cm-eof" {
		t.Fatalf("expected entry preserved on empty input, got %v", res2)
	}
	assertNoMutation(t, clientset2)

	// 3. RBAC Forbidden on delete preserves item in output without -DELETED suffix.
	clientset3 := fake.NewClientset(CreateTestConfigmap(testNamespace, "cm-forbidden", AppLabels))
	clientset3.PrependReactor("delete", "configmaps", func(clienttesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(corev1.Resource("configmaps"), "cm-forbidden", errors.New("forbidden"))
	})
	res3, err := DeleteResourceWithOptions(context.Background(), []ResourceInfo{{Name: "cm-forbidden", Reason: "unused"}}, clientset3, testNamespace, "ConfigMap", DeleteOptions{NoInteractive: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res3) != 1 || res3[0].Name != "cm-forbidden" {
		t.Fatalf("expected forbidden item preserved without -DELETED suffix, got %v", res3)
	}
}

func TestAllUnifiedSlackSingleCallAndValidYAML(t *testing.T) {
	httpmock.Activate()
	t.Cleanup(httpmock.DeactivateAndReset)

	const hook = "https://hooks.slack.com/services/T1/B1/SECRET"
	httpmock.RegisterResponder(http.MethodPost, hook, httpmock.NewStringResponder(http.StatusOK, "ok"))

	clientset := createTestAllClientset(t)
	apiExtClient, dynamicClient := createTestCRDs(t)

	// Table mode with Slack must send EXACTLY ONE notification containing both namespaced and cluster resources.
	opts := common.Opts{GroupBy: "namespace", WebhookURL: hook, ClusterName: "prod-eu"}
	if _, err := GetUnusedAll(&filters.Options{}, clientset, apiExtClient, dynamicClient, "table", opts); err != nil {
		t.Fatalf("GetUnusedAll table+slack error: %v", err)
	}
	if calls := httpmock.GetTotalCallCount(); calls != 1 {
		t.Fatalf("expected exactly 1 unified Slack notification, got %d", calls)
	}

	// YAML mode must produce valid single-document YAML cleanly convertible back to JSON.
	yamlOut, err := GetUnusedAll(&filters.Options{}, clientset, apiExtClient, dynamicClient, "yaml", common.Opts{GroupBy: "namespace"})
	if err != nil {
		t.Fatalf("GetUnusedAll yaml error: %v", err)
	}
	jsonBytes, err := yaml.YAMLToJSON([]byte(yamlOut))
	if err != nil {
		t.Fatalf("expected valid YAML from GetUnusedAll, got error %v:\n%s", err, yamlOut)
	}
	var decoded map[string]map[string][]string
	if err := json.Unmarshal(jsonBytes, &decoded); err != nil {
		t.Fatalf("failed decoding YAML->JSON: %v", err)
	}
	if !slices.Contains(decoded[testNamespace]["ConfigMap"], "configmap-1") || !slices.Contains(decoded[""]["ClusterRole"], "test-cluster-role") {
		t.Fatalf("expected unified namespaced + cluster resources in YAML, got %v", decoded)
	}
}

func TestMultiTrimWhitespaceUnsupportedFailFastAndOmitEmptyNamespace(t *testing.T) {
	clientset := createTestMultiResources(t)

	// Whitespace around CSV entries works and omits empty "" namespace key when no cluster resources requested.
	output, err := GetUnusedMulti(" cm , deployment ", &filters.Options{}, clientset, nil, nil, "json", common.Opts{GroupBy: "namespace"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	var parsed map[string]map[string][]string
	if err := json.Unmarshal([]byte(output), &parsed); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if _, hasEmptyNS := parsed[""]; hasEmptyNS {
		t.Fatalf("expected empty namespace key to be omitted when no cluster-scoped resources requested, got %v", parsed)
	}
	if !slices.Contains(parsed[testNamespace]["ConfigMap"], "configmap-1") {
		t.Fatalf("expected configmap-1 in output, got %v", parsed)
	}

	// Unsupported resource type fails fast with error.
	if _, err := GetUnusedMulti("cm,boguskind", &filters.Options{}, clientset, nil, nil, "json", common.Opts{GroupBy: "namespace"}); err == nil {
		t.Fatal("expected error for unsupported resource type")
	}
}

func TestFormatterGroupByResourcePluralsSortingAndShowReasonAlignment(t *testing.T) {
	origKinds := ResourceKindList
	t.Cleanup(func() { ResourceKindList = origKinds })
	ResourceKindList = nil // Verify built-in fallback works even without discovery!

	resources := map[string]map[string][]ResourceInfo{
		"Pvc": {
			"ns-b": {{Name: "pvc-2", Reason: "PVC is not in use"}, {Name: "pvc-1", Reason: ""}},
			"ns-a": {{Name: "pvc-0", Reason: "PVC is not in use"}},
		},
		"Crd": {
			"": {{Name: "widgets.example.com", Reason: "CRD has no instances"}},
		},
	}

	buf := FormatOutput(resources, common.Opts{GroupBy: "resource", ShowReason: true})
	out := buf.String()

	if !strings.Contains(out, "Unused persistentvolumeclaims:") {
		t.Errorf("expected proper plural for Pvc, got:\n%s", out)
	}
	if !strings.Contains(out, "Unused customresourcedefinitions:") {
		t.Errorf("expected proper plural for Crd, got:\n%s", out)
	}
	// Deterministic sorting: Crd comes before Pvc, ns-a comes before ns-b, pvc-1 before pvc-2.
	if strings.Index(out, "Unused customresourcedefinitions:") > strings.Index(out, "Unused persistentvolumeclaims:") {
		t.Errorf("expected deterministic alphabetical resource order, got:\n%s", out)
	}
	if strings.Index(out, "pvc-1") > strings.Index(out, "pvc-2") {
		t.Errorf("expected deterministic alphabetical item order, got:\n%s", out)
	}
	// Every data row must have 4 pipes-separated columns (5 '|' chars) even when Reason is empty!
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "pvc-1") {
			if cols := strings.Count(line, "|"); cols != 5 {
				t.Errorf("expected 4 aligned columns (5 '|') for empty reason row, got %d in %q", cols, line)
			}
		}
	}
}

func TestClusterCacheDeduplicatesHotLists(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-a"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-b"}},
		CreateTestConfigmap("ns-a", "cm-a", AppLabels),
		CreateTestConfigmap("ns-b", "cm-b", AppLabels),
		CreateTestPv("pv-1", "Available", AppLabels, "standard"),
		CreateTestClusterRole("cr-1", AppLabels),
	)
	apiExtClient, dynamicClient := createTestCRDs(t)

	var mu sync.Mutex
	listCounts := make(map[string]int)
	clientset.PrependReactor("list", "*", func(action clienttesting.Action) (bool, runtime.Object, error) {
		mu.Lock()
		key := action.GetResource().Resource + "/" + action.GetNamespace()
		listCounts[key]++
		mu.Unlock()
		return false, nil, nil
	})

	cache := NewClusterCache()
	filterOpts := &filters.Options{
		Context: WithClusterCache(context.Background(), cache),
	}

	if _, err := GetUnusedAll(filterOpts, clientset, apiExtClient, dynamicClient, "json", common.Opts{GroupBy: "namespace", Concurrency: 4}); err != nil {
		t.Fatalf("GetUnusedAll error: %v", err)
	}

	if cache.Hits() == 0 {
		t.Fatalf("expected ClusterCache hits > 0, got hits=%d misses=%d", cache.Hits(), cache.Misses())
	}

	for _, key := range []string{
		"pods/ns-a",
		"pods/ns-b",
		"deployments/ns-a",
		"deployments/ns-b",
		"statefulsets/ns-a",
		"statefulsets/ns-b",
		"services/ns-a",
		"services/ns-b",
		"ingresses/ns-a",
		"ingresses/ns-b",
		"clusterroles/",
		"clusterrolebindings/",
		"persistentvolumes/",
	} {
		if count := listCounts[key]; count != 1 {
			t.Errorf("expected %s to be listed exactly once via ClusterCache, got %d (all counts: %v)", key, count, listCounts)
		}
	}

	// Verify CalculateResourceDifference is exact and preserves order.
	diff := CalculateResourceDifference([]string{"a", "c"}, []string{"a", "b", "c", "d"})
	if !reflect.DeepEqual(diff, []string{"b", "d"}) {
		t.Fatalf("unexpected diff: %v", diff)
	}
}
