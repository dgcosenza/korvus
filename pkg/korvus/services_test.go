package korvus

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func createTestServices(t *testing.T) *fake.Clientset {
	clientset := fake.NewClientset()

	_, err := clientset.CoreV1().Namespaces().Create(context.TODO(), &corev1.Namespace{
		ObjectMeta: v1.ObjectMeta{Name: testNamespace},
	}, v1.CreateOptions{})
	if err != nil {
		t.Fatalf("Error creating namespace %s: %v", testNamespace, err)
	}

	svcs := []struct {
		name          string
		endpointCount int
		labels        map[string]string
	}{
		{name: "test-endpoint1", endpointCount: 0, labels: AppLabels},
		{name: "test-endpoint2", endpointCount: 1, labels: AppLabels},
		{name: "test-endpoint3", endpointCount: 1, labels: UsedLabels},
		{name: "test-endpoint4", endpointCount: 1, labels: UnusedLabels},
	}

	for _, s := range svcs {
		svc := CreateTestService(testNamespace, s.name)
		svc.Labels = s.labels
		if _, err := clientset.CoreV1().Services(testNamespace).Create(context.TODO(), svc, v1.CreateOptions{}); err != nil {
			t.Fatalf("Error creating fake service %s: %v", s.name, err)
		}
		ep := CreateTestEndpoint(testNamespace, s.name, s.endpointCount, s.labels)
		if _, err := clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.TODO(), ep, v1.CreateOptions{}); err != nil {
			t.Fatalf("Error creating fake endpoint %s: %v", s.name, err)
		}
	}

	return clientset
}

func TestGetEndpointsWithoutSubsets(t *testing.T) {
	clientset := createTestServices(t)

	servicesWithoutEndpoints, err := processNamespaceServices(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if len(servicesWithoutEndpoints) != 2 {
		t.Fatalf("Expected 2 services without endpoint, got %d (%v)", len(servicesWithoutEndpoints), servicesWithoutEndpoints)
	}

	if servicesWithoutEndpoints[0].Name != "test-endpoint1" || servicesWithoutEndpoints[1].Name != "test-endpoint4" {
		t.Errorf("Expected 'test-endpoint1' and 'test-endpoint4', got %s, %s", servicesWithoutEndpoints[0], servicesWithoutEndpoints[1])
	}
}

func TestGetUnusedServicesStructured(t *testing.T) {
	clientset := createTestServices(t)

	opts := common.Opts{
		NoInteractive: true,
		GroupBy:       "namespace",
	}

	output, err := GetUnusedServices(&filters.Options{}, clientset, "json", opts)
	if err != nil {
		t.Fatalf("Error calling GetUnusedServicesStructured: %v", err)
	}

	expectedOutput := map[string]map[string][]string{
		testNamespace: {
			"Service": {
				"test-endpoint1",
				"test-endpoint4",
			},
		},
	}

	var actualOutput map[string]map[string][]string
	if err := json.Unmarshal([]byte(output), &actualOutput); err != nil {
		t.Fatalf("Error unmarshaling actual output: %v", err)
	}

	if !reflect.DeepEqual(expectedOutput, actualOutput) {
		t.Errorf("Expected output %v, got %v", expectedOutput, actualOutput)
	}
}

func TestFilterOwnerReferencedServices(t *testing.T) {
	clientset := fake.NewClientset()

	_, err := clientset.CoreV1().Namespaces().Create(context.TODO(), &corev1.Namespace{
		ObjectMeta: v1.ObjectMeta{Name: testNamespace},
	}, v1.CreateOptions{})
	if err != nil {
		t.Fatalf("Error creating namespace %s: %v", testNamespace, err)
	}

	// Service owned by a Deployment.
	ownedService := CreateTestService(testNamespace, "owned-service")
	ownedService.OwnerReferences = []v1.OwnerReference{{Kind: "Deployment", Name: "test-deployment"}}

	// Standalone Service (its EndpointSlice IS owned by the Service, as Kubernetes always sets).
	standaloneService := CreateTestService(testNamespace, "standalone-service")

	createTestServiceObject(t, clientset, ownedService)
	createTestServiceObject(t, clientset, standaloneService)

	ownedSlice := CreateTestEndpoint(testNamespace, "owned-service-empty", 0, AppLabels)
	ownedSlice.Labels["kubernetes.io/service-name"] = "owned-service"
	ownedSlice.OwnerReferences = []v1.OwnerReference{{Kind: "Service", Name: "owned-service"}}

	standaloneSlice := CreateTestEndpoint(testNamespace, "standalone-service-empty", 0, AppLabels)
	standaloneSlice.Labels["kubernetes.io/service-name"] = "standalone-service"
	standaloneSlice.OwnerReferences = []v1.OwnerReference{{Kind: "Service", Name: "standalone-service"}}

	if _, err := clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.TODO(), ownedSlice, v1.CreateOptions{}); err != nil {
		t.Fatalf("Error creating fake endpoint slice: %v", err)
	}
	if _, err := clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.TODO(), standaloneSlice, v1.CreateOptions{}); err != nil {
		t.Fatalf("Error creating fake endpoint slice: %v", err)
	}

	// Without --ignore-owner-references: both services are unused.
	unusedWithoutFilter, err := processNamespaceServices(clientset, testNamespace, &filters.Options{IgnoreOwnerReferences: false}, common.Opts{})
	if err != nil {
		t.Fatalf("Error retrieving unused services: %v", err)
	}
	if len(unusedWithoutFilter) != 2 {
		t.Fatalf("Expected 2 unused Services without filter, got %d (%v)", len(unusedWithoutFilter), unusedWithoutFilter)
	}

	// With --ignore-owner-references: owned-service is skipped, standalone-service is STILL reported
	// even though its EndpointSlice has an OwnerReference pointing to standalone-service!
	unusedWithFilter, err := processNamespaceServices(clientset, testNamespace, &filters.Options{IgnoreOwnerReferences: true}, common.Opts{})
	if err != nil {
		t.Fatalf("Error retrieving unused services: %v", err)
	}
	if len(unusedWithFilter) != 1 || unusedWithFilter[0].Name != "standalone-service" {
		t.Fatalf("Expected only standalone-service, got %v", unusedWithFilter)
	}
}

func TestServicesMultiSliceExternalNameAndOverrides(t *testing.T) {
	clientset := fake.NewClientset(&corev1.Namespace{ObjectMeta: v1.ObjectMeta{Name: testNamespace}})

	// 1. Multi-slice service: 1 populated + 1 empty -> USED!
	createTestServiceObject(t, clientset, CreateTestService(testNamespace, "multi-used"))
	s1 := CreateTestEndpoint(testNamespace, "multi-used-1", 2, nil)
	s1.Labels["kubernetes.io/service-name"] = "multi-used"
	s2 := CreateTestEndpoint(testNamespace, "multi-used-2", 0, nil)
	s2.Labels["kubernetes.io/service-name"] = "multi-used"
	_, _ = clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.Background(), s1, v1.CreateOptions{})
	_, _ = clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.Background(), s2, v1.CreateOptions{})

	// 2. Multi-slice service: 2 empty slices -> UNUSED, reported ONCE!
	createTestServiceObject(t, clientset, CreateTestService(testNamespace, "multi-empty"))
	e1 := CreateTestEndpoint(testNamespace, "multi-empty-1", 0, nil)
	e1.Labels["kubernetes.io/service-name"] = "multi-empty"
	e2 := CreateTestEndpoint(testNamespace, "multi-empty-2", 0, nil)
	e2.Labels["kubernetes.io/service-name"] = "multi-empty"
	_, _ = clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.Background(), e1, v1.CreateOptions{})
	_, _ = clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.Background(), e2, v1.CreateOptions{})

	// 3. Slice with empty kubernetes.io/service-name label is safely skipped.
	emptyLabelSlice := CreateTestEndpoint(testNamespace, "orphan-slice", 0, nil)
	delete(emptyLabelSlice.Labels, "kubernetes.io/service-name")
	_, _ = clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.Background(), emptyLabelSlice, v1.CreateOptions{})

	// 4. ExternalName Service -> skipped by default.
	extSvc := CreateTestService(testNamespace, "ext-dns")
	extSvc.Spec.Type = corev1.ServiceTypeExternalName
	extSvc.Spec.ExternalName = "db.example.com"
	createTestServiceObject(t, clientset, extSvc)

	// 5. ExternalName Service explicitly marked unused via korvus/used=false (with 0 slices) -> UNUSED.
	extUnused := CreateTestService(testNamespace, "ext-unused")
	extUnused.Spec.Type = corev1.ServiceTypeExternalName
	extUnused.Spec.ExternalName = "old.example.com"
	extUnused.Labels = map[string]string{"korvus/used": "false"}
	createTestServiceObject(t, clientset, extUnused)

	// 6. Regular service with 0 slices and kor/used=false annotation -> UNUSED.
	annUnused := CreateTestService(testNamespace, "zero-slice-annotated")
	annUnused.Annotations = map[string]string{"kor/used": "false"}
	createTestServiceObject(t, clientset, annUnused)

	result, err := processNamespaceServices(clientset, testNamespace, &filters.Options{}, common.Opts{})
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	got := make(map[string]string, len(result))
	for _, item := range result {
		if _, dup := got[item.Name]; dup {
			t.Fatalf("Duplicate service reported: %s", item.Name)
		}
		got[item.Name] = item.Reason
	}

	want := map[string]string{
		"multi-empty":          "Service has no endpointslices",
		"ext-unused":           "Marked with unused label",
		"zero-slice-annotated": "Marked with unused label",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Expected %v, got %v", want, got)
	}
}

func createTestPendingDeletionService(name string, labels map[string]string) *corev1.Service {
	service := CreateTestService(testNamespace, name)
	service.Labels = labels
	service.Finalizers = []string{"example.com/finalizer"}
	service.DeletionTimestamp = &v1.Time{Time: time.Now()}
	return service
}

func createTestServiceEndpoints(t *testing.T, clientset *fake.Clientset, serviceName string, endpointCount int) {
	t.Helper()
	endpoint := CreateTestEndpoint(testNamespace, serviceName+"-slice", endpointCount, map[string]string{})
	endpoint.Labels["kubernetes.io/service-name"] = serviceName
	if _, err := clientset.DiscoveryV1().EndpointSlices(testNamespace).Create(context.TODO(), endpoint, v1.CreateOptions{}); err != nil {
		t.Fatalf("Error creating fake endpoint slice: %v", err)
	}
}

func createTestServiceObject(t *testing.T, clientset *fake.Clientset, service *corev1.Service) {
	t.Helper()
	if _, err := clientset.CoreV1().Services(testNamespace).Create(context.TODO(), service, v1.CreateOptions{}); err != nil {
		t.Fatalf("Error creating fake service: %v", err)
	}
}

func TestProcessNamespaceServicesPendingDeletion(t *testing.T) {
	stuckInfo := func(name string) ResourceInfo {
		return ResourceInfo{Name: name, Reason: pendingDeletionReason}
	}

	tests := []struct {
		name       string
		filterOpts *filters.Options
		setup      func(t *testing.T, clientset *fake.Clientset)
		expected   []ResourceInfo
	}{
		{
			name:       "stuck service with endpoints is reported with the finalizer reason",
			filterOpts: &filters.Options{},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{}))
				createTestServiceEndpoints(t, clientset, "stuck-svc", 1)
			},
			expected: []ResourceInfo{stuckInfo("stuck-svc")},
		},
		{
			name:       "stuck service without an endpointslice object is reported",
			filterOpts: &filters.Options{},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{}))
			},
			expected: []ResourceInfo{stuckInfo("stuck-svc")},
		},
		{
			name:       "stuck service without endpoints is reported once",
			filterOpts: &filters.Options{},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{}))
				createTestServiceEndpoints(t, clientset, "stuck-svc", 0)
			},
			expected: []ResourceInfo{stuckInfo("stuck-svc")},
		},
		{
			name:       "stuck service marked unused is reported once with the finalizer reason",
			filterOpts: &filters.Options{},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{"kor/used": "false"}))
				createTestServiceEndpoints(t, clientset, "stuck-svc", 1)
			},
			expected: []ResourceInfo{stuckInfo("stuck-svc")},
		},
		{
			name:       "service with a deletion timestamp but no finalizers is not reported as stuck",
			filterOpts: &filters.Options{},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				service := createTestPendingDeletionService("svc", map[string]string{})
				service.Finalizers = nil
				createTestServiceObject(t, clientset, service)
				createTestServiceEndpoints(t, clientset, "svc", 1)
			},
			expected: nil,
		},
		{
			name:       "unused service keeps its reason next to a stuck one",
			filterOpts: &filters.Options{},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{}))
				createTestServiceEndpoints(t, clientset, "stuck-svc", 0)
				createTestServiceObject(t, clientset, CreateTestService(testNamespace, "empty-svc"))
				createTestServiceEndpoints(t, clientset, "empty-svc", 0)
				createTestServiceObject(t, clientset, CreateTestService(testNamespace, "used-svc"))
				createTestServiceEndpoints(t, clientset, "used-svc", 1)
			},
			expected: []ResourceInfo{{Name: "empty-svc", Reason: "Service has no endpointslices"}, stuckInfo("stuck-svc")},
		},
		{
			name:       "owner references are skipped when ignoring them",
			filterOpts: &filters.Options{IgnoreOwnerReferences: true},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				service := createTestPendingDeletionService("stuck-svc", map[string]string{})
				service.OwnerReferences = []v1.OwnerReference{{Kind: "Deployment", Name: "test-deployment"}}
				createTestServiceObject(t, clientset, service)
				createTestServiceEndpoints(t, clientset, "stuck-svc", 1)
			},
			expected: nil,
		},
		{
			name:       "kor/used=true is skipped",
			filterOpts: &filters.Options{},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{"kor/used": "true"}))
				createTestServiceEndpoints(t, clientset, "stuck-svc", 1)
			},
			expected: nil,
		},
		{
			name:       "excluded labels are skipped",
			filterOpts: &filters.Options{ExcludeLabels: []string{"team=a"}},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{"team": "a"}))
				createTestServiceObject(t, clientset, createTestPendingDeletionService("other-svc", map[string]string{"team": "b"}))
			},
			expected: []ResourceInfo{stuckInfo("other-svc")},
		},
		{
			name:       "only included labels are listed",
			filterOpts: &filters.Options{IncludeLabels: "team=a"},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				createTestServiceObject(t, clientset, createTestPendingDeletionService("stuck-svc", map[string]string{"team": "a"}))
				createTestServiceObject(t, clientset, createTestPendingDeletionService("other-svc", map[string]string{"team": "b"}))
			},
			expected: []ResourceInfo{stuckInfo("stuck-svc")},
		},
		{
			name:       "services newer than the age filter allows are skipped",
			filterOpts: &filters.Options{OlderThan: "1h"},
			setup: func(t *testing.T, clientset *fake.Clientset) {
				service := createTestPendingDeletionService("stuck-svc", map[string]string{})
				service.CreationTimestamp = v1.Time{Time: time.Now()}
				createTestServiceObject(t, clientset, service)
				createTestServiceEndpoints(t, clientset, "stuck-svc", 1)
			},
			expected: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clientset := fake.NewClientset()
			tt.setup(t, clientset)

			result, err := processNamespaceServices(clientset, testNamespace, tt.filterOpts, common.Opts{})
			if err != nil {
				t.Fatalf("Expected no error, got %v", err)
			}

			if !slices.Equal(result, tt.expected) {
				t.Errorf("Expected %v, got %v", tt.expected, result)
			}
		})
	}
}
