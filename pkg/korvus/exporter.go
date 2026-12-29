package korvus

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	apiextensionsclientset "k8s.io/apiextensions-api/pkg/client/clientset/clientset"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
)

const (
	defaultExporterAddr          = ":8080"
	defaultExporterMetricsPath   = "/metrics"
	defaultExporterInterval      = 10 * time.Minute
	minExporterInterval          = time.Minute
	defaultExporterScrapeTimeout = 5 * time.Minute
	exporterShutdownGracePeriod  = 10 * time.Second
)

type orphanedResourceMetric struct {
	kind         string
	namespace    string
	resourceName string
}

type exporterSnapshot struct {
	resources      []orphanedResourceMetric
	scrapeSuccess  float64
	scrapeDuration float64
	hasScraped     bool
}

type exporterCollector struct {
	orphanedDesc       *prometheus.Desc
	scrapeSuccessDesc  *prometheus.Desc
	scrapeDurationDesc *prometheus.Desc
	snapshot           atomic.Pointer[exporterSnapshot]
}

func newExporterCollector() *exporterCollector {
	return &exporterCollector{
		orphanedDesc: prometheus.NewDesc(
			"kubernetes_orphaned_resources",
			"Orphaned resources in Kubernetes",
			[]string{"kind", "namespace", "resourceName"},
			nil,
		),
		scrapeSuccessDesc: prometheus.NewDesc(
			"korvus_exporter_scrape_success",
			"Whether the last Korvus exporter scrape succeeded (1 for success, 0 for failure)",
			nil,
			nil,
		),
		scrapeDurationDesc: prometheus.NewDesc(
			"korvus_exporter_scrape_duration_seconds",
			"Duration of the last Korvus exporter scrape in seconds",
			nil,
			nil,
		),
	}
}

func (c *exporterCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.orphanedDesc
	ch <- c.scrapeSuccessDesc
	ch <- c.scrapeDurationDesc
}

func (c *exporterCollector) Collect(ch chan<- prometheus.Metric) {
	snap := c.snapshot.Load()
	if snap == nil {
		ch <- prometheus.MustNewConstMetric(c.scrapeSuccessDesc, prometheus.GaugeValue, 0)
		ch <- prometheus.MustNewConstMetric(c.scrapeDurationDesc, prometheus.GaugeValue, 0)
		return
	}

	ch <- prometheus.MustNewConstMetric(c.scrapeSuccessDesc, prometheus.GaugeValue, snap.scrapeSuccess)
	ch <- prometheus.MustNewConstMetric(c.scrapeDurationDesc, prometheus.GaugeValue, snap.scrapeDuration)

	for _, r := range snap.resources {
		ch <- prometheus.MustNewConstMetric(
			c.orphanedDesc,
			prometheus.GaugeValue,
			1,
			r.kind,
			r.namespace,
			r.resourceName,
		)
	}
}

func (c *exporterCollector) StoreSuccess(data map[string]map[string][]ResourceInfo, groupBy string, duration time.Duration) {
	metrics := buildOrphanedResourceMetrics(data, groupBy)
	c.snapshot.Store(&exporterSnapshot{
		resources:      metrics,
		scrapeSuccess:  1,
		scrapeDuration: duration.Seconds(),
		hasScraped:     true,
	})
}

func (c *exporterCollector) StoreFailure(duration time.Duration) {
	var prevResources []orphanedResourceMetric
	if prev := c.snapshot.Load(); prev != nil {
		prevResources = prev.resources
	}
	c.snapshot.Store(&exporterSnapshot{
		resources:      prevResources,
		scrapeSuccess:  0,
		scrapeDuration: duration.Seconds(),
		hasScraped:     true,
	})
}

func (c *exporterCollector) IsReady() bool {
	snap := c.snapshot.Load()
	return snap != nil && snap.hasScraped && snap.scrapeSuccess == 1
}

func buildOrphanedResourceMetrics(data map[string]map[string][]ResourceInfo, groupBy string) []orphanedResourceMetric {
	var metrics []orphanedResourceMetric
	for _, outerKey := range sortedMapKeys(data) {
		innerMap := data[outerKey]
		for _, innerKey := range sortedMapKeys(innerMap) {
			items := sortedResourceInfos(innerMap[innerKey])
			for _, item := range items {
				kind, namespace := innerKey, outerKey
				if groupBy == "resource" {
					kind, namespace = outerKey, innerKey
				}
				metrics = append(metrics, orphanedResourceMetric{
					kind:         kind,
					namespace:    namespace,
					resourceName: item.Name,
				})
			}
		}
	}
	return metrics
}

func parseExporterInterval(raw string) (time.Duration, error) {
	val := strings.TrimSpace(raw)
	if val == "" {
		if envVal := strings.TrimSpace(os.Getenv("KORVUS_EXPORTER_INTERVAL")); envVal != "" {
			val = envVal
		} else if envVal := strings.TrimSpace(os.Getenv("EXPORTER_INTERVAL")); envVal != "" {
			val = envVal
		} else {
			return defaultExporterInterval, nil
		}
	}

	var d time.Duration
	if minutes, err := strconv.Atoi(val); err == nil {
		d = time.Duration(minutes) * time.Minute
	} else {
		parsed, parseErr := time.ParseDuration(val)
		if parseErr != nil {
			return 0, fmt.Errorf("invalid exporter interval %q: %w", val, parseErr)
		}
		d = parsed
	}

	if d < minExporterInterval {
		return 0, fmt.Errorf("exporter interval must be at least %s, got %s", minExporterInterval, d)
	}
	return d, nil
}

func resolveExporterAddr(configured string) string {
	if addr := strings.TrimSpace(configured); addr != "" {
		return addr
	}
	if envAddr := strings.TrimSpace(os.Getenv("KORVUS_EXPORTER_ADDR")); envAddr != "" {
		return envAddr
	}
	if envAddr := strings.TrimSpace(os.Getenv("EXPORTER_ADDR")); envAddr != "" {
		return envAddr
	}
	return defaultExporterAddr
}

func normalizeMetricsPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return defaultExporterMetricsPath
	}
	if !strings.HasPrefix(trimmed, "/") {
		return "/" + trimmed
	}
	return trimmed
}

// ValidateExporterMetricsPath normalizes and validates the HTTP route path used for Prometheus metrics,
// rejecting paths that conflict with built-in health probes or contain ServeMux pattern metacharacters.
func ValidateExporterMetricsPath(path string) (string, error) {
	normalized := normalizeMetricsPath(path)
	if normalized == "/healthz" || normalized == "/readyz" {
		return "", fmt.Errorf("invalid --exporter-metrics-path %q: conflicts with built-in probe endpoint", normalized)
	}
	if strings.ContainsAny(normalized, "?#{}*") {
		return "", fmt.Errorf("invalid --exporter-metrics-path %q: contains disallowed URL or ServeMux pattern characters", normalized)
	}
	for _, r := range normalized {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("invalid --exporter-metrics-path %q: contains whitespace or control characters", normalized)
		}
	}
	return normalized, nil
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func newExporterMux(collector *exporterCollector, registry *prometheus.Registry, metricsPath string) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle(metricsPath, withSecurityHeaders(promhttp.HandlerFor(registry, promhttp.HandlerOpts{})))
	mux.Handle("/healthz", withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})))
	mux.Handle("/readyz", withSecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		if collector.IsReady() {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ready\n"))
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("not ready\n"))
	})))
	return mux
}

func newExporterHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

func collectUnusedResources(
	filterOptions *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	opts common.Opts,
	resourceList []string,
) (map[string]map[string][]ResourceInfo, error) {
	if len(resourceList) == 0 || (len(resourceList) == 1 && strings.EqualFold(strings.TrimSpace(resourceList[0]), "all")) {
		return collectUnusedAll(filterOptions, clientset, apiExtClient, dynamicClient, opts)
	}
	return collectUnusedMulti(strings.Join(resourceList, ","), filterOptions, clientset, apiExtClient, dynamicClient, opts)
}

func getUnusedResources(
	filterOptions *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	outputFormat string,
	opts common.Opts,
	resourceList []string,
) (string, error) {
	resources, err := collectUnusedResources(filterOptions, clientset, apiExtClient, dynamicClient, opts, resourceList)
	if err != nil {
		return "", err
	}
	return formatUnusedResources(filterOptions.RequestContext(), resources, outputFormat, opts)
}

func runExporterScrape(
	parentCtx context.Context,
	scrapeTimeout time.Duration,
	collector *exporterCollector,
	filterOptions *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	opts common.Opts,
	resourceList []string,
) {
	start := time.Now()
	scrapeCtx, cancel := context.WithTimeout(parentCtx, scrapeTimeout)
	defer cancel()

	// Each scrape uses a fresh ClusterCache and resolves namespaces freshly.
	scrapeOpts := filterOptions.WithContext(WithClusterCache(scrapeCtx, NewClusterCache()))
	data, err := collectUnusedResources(scrapeOpts, clientset, apiExtClient, dynamicClient, opts, resourceList)
	duration := time.Since(start)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Exporter scrape failed: %v\n", err)
		collector.StoreFailure(duration)
		return
	}
	collector.StoreSuccess(data, opts.GroupBy, duration)
}

func runExporterWithListener(
	ctx context.Context,
	ln net.Listener,
	interval time.Duration,
	scrapeTimeout time.Duration,
	filterOptions *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	opts common.Opts,
	resourceList []string,
) error {
	if opts.DeleteFlag {
		return errors.New("cannot use --delete in exporter mode")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if filterOptions == nil {
		filterOptions = filters.NewFilterOptions()
	}
	if scrapeTimeout <= 0 {
		scrapeTimeout = defaultExporterScrapeTimeout
	}

	metricsPath, err := ValidateExporterMetricsPath(opts.ExporterMetricsPath)
	if err != nil {
		return err
	}

	collector := newExporterCollector()
	registry := prometheus.NewRegistry()
	registry.MustRegister(collector)

	mux := newExporterMux(collector, registry, metricsPath)
	server := newExporterHTTPServer(ln.Addr().String(), mux)

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runExporterScrape(runCtx, scrapeTimeout, collector, filterOptions, clientset, apiExtClient, dynamicClient, opts, resourceList)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				runExporterScrape(runCtx, scrapeTimeout, collector, filterOptions, clientset, apiExtClient, dynamicClient, opts, resourceList)
			}
		}
	}()

	serverErrCh := make(chan error, 1)
	go func() {
		fmt.Fprintf(os.Stderr, "Korvus exporter listening on %s (metrics=%s, interval=%s)\n", ln.Addr().String(), metricsPath, interval)
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrCh <- err
			return
		}
		serverErrCh <- nil
	}()

	var serveErr error
	select {
	case <-ctx.Done():
		cancelRun()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), exporterShutdownGracePeriod)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			serveErr = fmt.Errorf("exporter shutdown error: %w", err)
		}
		if err := <-serverErrCh; err != nil && serveErr == nil {
			serveErr = err
		}
	case err := <-serverErrCh:
		cancelRun()
		serveErr = err
	}

	wg.Wait()
	return serveErr
}

// Exporter runs the hardened Korvus Prometheus metrics HTTP server until the context is canceled.
func Exporter(
	filterOptions *filters.Options,
	clientset kubernetes.Interface,
	apiExtClient apiextensionsclientset.Interface,
	dynamicClient dynamic.Interface,
	_ string,
	opts common.Opts,
	resourceList []string,
) error {
	if opts.DeleteFlag {
		return errors.New("cannot use --delete in exporter mode")
	}

	if _, err := ValidateExporterMetricsPath(opts.ExporterMetricsPath); err != nil {
		return err
	}

	interval, err := parseExporterInterval(opts.ExporterInterval)
	if err != nil {
		return err
	}

	scrapeTimeout := defaultExporterScrapeTimeout
	if opts.ScrapeTimeout > 0 {
		scrapeTimeout = time.Duration(opts.ScrapeTimeout)
	}

	addr := resolveExporterAddr(opts.ExporterAddr)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}

	ctx := context.Background()
	if filterOptions != nil && filterOptions.Context != nil {
		ctx = filterOptions.Context
	}

	return runExporterWithListener(ctx, ln, interval, scrapeTimeout, filterOptions, clientset, apiExtClient, dynamicClient, opts, resourceList)
}
