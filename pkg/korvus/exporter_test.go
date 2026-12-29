package korvus

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

func gatherMetricFamilies(t *testing.T, reg *prometheus.Registry) map[string]*dto.MetricFamily {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}
	byName := make(map[string]*dto.MetricFamily, len(families))
	for _, f := range families {
		byName[f.GetName()] = f
	}
	return byName
}

func TestExporterCollectorGroupByNamespaceAndResource(t *testing.T) {
	collector := newExporterCollector()
	reg := prometheus.NewRegistry()
	reg.MustRegister(collector)

	dataByNS := map[string]map[string][]ResourceInfo{
		"default": {
			"ConfigMap": {{Name: "script", Reason: "ConfigMap is not used in any pod or container"}},
		},
	}
	collector.StoreSuccess(dataByNS, "namespace", 250*time.Millisecond)

	families := gatherMetricFamilies(t, reg)
	orphaned := families["kubernetes_orphaned_resources"]
	if orphaned == nil || len(orphaned.Metric) != 1 {
		t.Fatalf("expected 1 orphaned metric, got %+v", orphaned)
	}
	labels := map[string]string{}
	for _, lp := range orphaned.Metric[0].Label {
		labels[lp.GetName()] = lp.GetValue()
	}
	if labels["kind"] != "ConfigMap" || labels["namespace"] != "default" || labels["resourceName"] != "script" {
		t.Fatalf("unexpected labels: %v", labels)
	}
	if got := orphaned.Metric[0].GetGauge().GetValue(); got != 1 {
		t.Fatalf("expected value 1, got %v", got)
	}

	if got := families["korvus_exporter_scrape_success"].Metric[0].GetGauge().GetValue(); got != 1 {
		t.Fatalf("expected scrape_success 1, got %v", got)
	}
	if got := families["korvus_exporter_scrape_duration_seconds"].Metric[0].GetGauge().GetValue(); got <= 0 {
		t.Fatalf("expected positive scrape_duration_seconds, got %v", got)
	}

	// Switch to group-by resource snapshot atomically.
	dataByRes := map[string]map[string][]ResourceInfo{
		"Secret": {
			"prod": {{Name: "orphan-sec", Reason: "unused"}},
		},
	}
	collector.StoreSuccess(dataByRes, "resource", 100*time.Millisecond)

	families = gatherMetricFamilies(t, reg)
	orphaned = families["kubernetes_orphaned_resources"]
	if orphaned == nil || len(orphaned.Metric) != 1 {
		t.Fatalf("expected 1 orphaned metric after atomic swap, got %+v", orphaned)
	}
	labels = map[string]string{}
	for _, lp := range orphaned.Metric[0].Label {
		labels[lp.GetName()] = lp.GetValue()
	}
	if labels["kind"] != "Secret" || labels["namespace"] != "prod" || labels["resourceName"] != "orphan-sec" {
		t.Fatalf("unexpected labels after resource groupBy: %v", labels)
	}
}

func TestExporterEndpointsSecurityHeadersAndReadiness(t *testing.T) {
	collector := newExporterCollector()
	reg := prometheus.NewRegistry()
	reg.MustRegister(collector)
	mux := newExporterMux(collector, reg, "/metrics")

	// Before first scrape: /healthz -> 200, /readyz -> 503.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /healthz 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("Cache-Control") != "no-store" ||
		rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers on /healthz: %v", rec.Header())
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected /readyz 503 before scrape, got %d", rec.Code)
	}

	// After successful scrape: /readyz -> 200.
	collector.StoreSuccess(map[string]map[string][]ResourceInfo{
		"default": {"ConfigMap": {{Name: "cm-1", Reason: "unused"}}},
	}, "namespace", 50*time.Millisecond)

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /readyz 200 after scrape, got %d", rec.Code)
	}

	// After scrape failure: /readyz -> 503, previous orphaned metric preserved, scrape_success -> 0.
	collector.StoreFailure(10 * time.Millisecond)

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected /readyz 503 after scrape failure, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /metrics 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`kubernetes_orphaned_resources{kind="ConfigMap",namespace="default",resourceName="cm-1"} 1`,
		`korvus_exporter_scrape_success 0`,
		`korvus_exporter_scrape_duration_seconds`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("expected metrics body to contain %q, got:\n%s", want, body)
		}
	}
}

func TestExporterIntervalParsingAndDeleteRefusal(t *testing.T) {
	t.Setenv("KORVUS_EXPORTER_INTERVAL", "")
	t.Setenv("EXPORTER_INTERVAL", "")

	d, err := parseExporterInterval("")
	if err != nil || d != 10*time.Minute {
		t.Fatalf("expected default 10m, got %v, %v", d, err)
	}
	d, err = parseExporterInterval("5")
	if err != nil || d != 5*time.Minute {
		t.Fatalf("expected legacy 5m, got %v, %v", d, err)
	}
	d, err = parseExporterInterval("90s")
	if err != nil || d != 90*time.Second {
		t.Fatalf("expected 90s, got %v, %v", d, err)
	}
	if _, err := parseExporterInterval("30s"); err == nil {
		t.Fatal("expected interval < 1m to fail validation")
	}
	if _, err := parseExporterInterval("0"); err == nil {
		t.Fatal("expected interval 0 to fail validation")
	}

	// Exporter must refuse --delete.
	if err := Exporter(&filters.Options{}, fake.NewClientset(), nil, nil, "json", common.Opts{DeleteFlag: true}, nil); err == nil {
		t.Fatal("expected Exporter to refuse --delete")
	}
}

func TestExporterRunShowReasonFreshNamespacesAndGracefulShutdown(t *testing.T) {
	clientset := createTestMultiResources(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to open ephemeral listener: %v", err)
	}
	addr := ln.Addr().String()

	ctx, cancel := context.WithCancel(context.Background())
	opts := common.Opts{
		GroupBy:             "namespace",
		ShowReason:          true, // Previously froze exporter due to JSON string-slice unmarshal bug!
		ExporterMetricsPath: "/custom-metrics",
	}
	filterOpts := &filters.Options{
		Context: ctx,
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- runExporterWithListener(ctx, ln, time.Hour, 10*time.Second, filterOpts, clientset, nil, nil, opts, []string{"configmap"})
	}()

	// Wait for readiness.
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		resp, reqErr := client.Get("http://" + addr + "/readyz")
		if reqErr == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		cancel()
		t.Fatal("exporter did not become ready with --show-reason enabled")
	}

	resp, err := client.Get("http://" + addr + "/custom-metrics")
	if err != nil {
		cancel()
		t.Fatalf("failed fetching /custom-metrics: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	body := string(bodyBytes)

	if !strings.Contains(body, `kubernetes_orphaned_resources{kind="ConfigMap",namespace="test-namespace",resourceName="configmap-1"} 1`) {
		cancel()
		t.Fatalf("expected configmap-1 metric with ShowReason=true, got:\n%s", body)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("expected clean shutdown error=nil, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("exporter did not shut down cleanly after context cancellation")
	}
}

func TestExporterScrapeHandlesTransientErrorAndRefreshesNamespaces(t *testing.T) {
	clientset := fake.NewClientset(
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-1"}},
		CreateTestConfigmap("ns-1", "cm-1", AppLabels),
	)
	collector := newExporterCollector()
	filterOpts := &filters.Options{}
	opts := common.Opts{GroupBy: "namespace"}

	// First scrape succeeds with ns-1/cm-1.
	runExporterScrape(context.Background(), 5*time.Second, collector, filterOpts, clientset, nil, nil, opts, []string{"configmap"})
	if !collector.IsReady() {
		t.Fatal("expected collector ready after first scrape")
	}

	// Simulate transient API outage: must NOT exit, flips readiness to false.
	failReactor := true
	clientset.PrependReactor("list", "namespaces", func(clienttesting.Action) (bool, runtime.Object, error) {
		if failReactor {
			return true, nil, errors.New("apiserver temporarily unavailable")
		}
		return false, nil, nil
	})
	runExporterScrape(context.Background(), 5*time.Second, collector, filterOpts, clientset, nil, nil, opts, []string{"configmap"})
	if collector.IsReady() {
		t.Fatal("expected collector not ready after failed scrape")
	}

	// Recover API and add ns-2/cm-2: next scrape must discover ns-2 freshly!
	failReactor = false
	_, _ = clientset.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-2"}}, metav1.CreateOptions{})
	_, _ = clientset.CoreV1().ConfigMaps("ns-2").Create(context.Background(), CreateTestConfigmap("ns-2", "cm-2", AppLabels), metav1.CreateOptions{})

	runExporterScrape(context.Background(), 5*time.Second, collector, filterOpts, clientset, nil, nil, opts, []string{"configmap"})
	if !collector.IsReady() {
		t.Fatal("expected collector ready after recovery")
	}
	snap := collector.snapshot.Load()
	if len(snap.resources) != 2 {
		t.Fatalf("expected 2 orphaned configmaps across ns-1 and newly-added ns-2, got %+v", snap.resources)
	}
}

func TestGetUnusedResourcesAll(t *testing.T) {
	clientset := createTestMultiResources(t)

	filterOpts := &filters.Options{
		IncludeNamespaces: []string{testNamespace},
	}
	opts := common.Opts{GroupBy: "namespace"}
	output, err := getUnusedResources(filterOpts, clientset, nil, nil, "json", opts, nil)
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if !strings.Contains(output, "configmap-1") {
		t.Errorf("Expected configmap-1 in output, got %s", output)
	}
}

func TestGetUnusedResourcesAllExplicit(t *testing.T) {
	clientset := createTestMultiResources(t)

	filterOpts := &filters.Options{
		IncludeNamespaces: []string{testNamespace},
	}
	opts := common.Opts{GroupBy: "namespace"}
	output, err := getUnusedResources(filterOpts, clientset, nil, nil, "json", opts, []string{"all"})
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if !strings.Contains(output, "configmap-1") {
		t.Errorf("Expected configmap-1 in output, got %s", output)
	}
}

func TestGetUnusedResourcesSpecific(t *testing.T) {
	clientset := createTestMultiResources(t)

	opts := common.Opts{GroupBy: "namespace"}
	output, err := getUnusedResources(&filters.Options{}, clientset, nil, nil, "json", opts, []string{"configmap"})
	if err != nil {
		t.Fatalf("Expected no error, got %v", err)
	}
	if !strings.Contains(output, "configmap-1") {
		t.Errorf("Expected configmap-1 in output, got %s", output)
	}
}

func TestValidateExporterMetricsPath(t *testing.T) {
	valid := map[string]string{
		"":            "/metrics",
		"metrics":     "/metrics",
		"/custom":     "/custom",
		"prom/metric": "/prom/metric",
	}
	for in, want := range valid {
		got, err := ValidateExporterMetricsPath(in)
		if err != nil {
			t.Fatalf("ValidateExporterMetricsPath(%q) unexpected error: %v", in, err)
		}
		if got != want {
			t.Fatalf("ValidateExporterMetricsPath(%q) = %q, want %q", in, got, want)
		}
	}

	invalid := []string{
		"/healthz",
		"healthz",
		"/readyz",
		"/metrics/{id}",
		"/metrics?foo=1",
		"/metrics#frag",
		"/metrics*",
		"GET /metrics",
		"/metrics\nInjected",
	}
	for _, in := range invalid {
		if got, err := ValidateExporterMetricsPath(in); err == nil {
			t.Fatalf("ValidateExporterMetricsPath(%q) = %q, expected error", in, got)
		}
	}
}

func TestRunExporterWithListenerExitsPromptlyOnServerError(t *testing.T) {
	clientset := fake.NewClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}
	// Close the listener before serving so server.Serve fails while ctx is still active.
	_ = ln.Close()

	errCh := make(chan error, 1)
	go func() {
		errCh <- runExporterWithListener(
			context.Background(),
			ln,
			time.Minute,
			5*time.Second,
			&filters.Options{},
			clientset,
			nil,
			nil,
			common.Opts{GroupBy: "namespace", ExporterMetricsPath: "/metrics"},
			[]string{"configmap"},
		)
	}()

	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("expected listener error, got nil")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runExporterWithListener deadlocked after server.Serve error")
	}
}
