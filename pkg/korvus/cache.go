package korvus

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	networkingv1 "k8s.io/api/networking/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	storagev1 "k8s.io/api/storage/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/dgcosenza/korvus/pkg/filters"
)

type clusterCacheContextKey struct{}

type cacheKey struct {
	resource      string
	namespace     string
	labelSelector string
}

type cacheEntry struct {
	once  sync.Once
	value any
	err   error
}

// ClusterCache caches Kubernetes API List responses per scan using keyed singleflight.
// It is safe for concurrent use across goroutines within a single scan or scrape.
type ClusterCache struct {
	mu      sync.Mutex
	entries map[cacheKey]*cacheEntry
	hits    atomic.Int64
	misses  atomic.Int64
}

// NewClusterCache returns a new empty per-scan ClusterCache.
func NewClusterCache() *ClusterCache {
	return &ClusterCache{
		entries: make(map[cacheKey]*cacheEntry),
	}
}

// WithClusterCache attaches cache to ctx. If cache is nil, a new ClusterCache is created.
func WithClusterCache(ctx context.Context, cache *ClusterCache) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if cache == nil {
		cache = NewClusterCache()
	}
	return context.WithValue(ctx, clusterCacheContextKey{}, cache)
}

// ClusterCacheFromContext retrieves the ClusterCache attached to ctx, or nil if absent.
func ClusterCacheFromContext(ctx context.Context) *ClusterCache {
	if ctx == nil {
		return nil
	}
	cache, _ := ctx.Value(clusterCacheContextKey{}).(*ClusterCache)
	return cache
}

// Hits returns the number of cache hits served without calling the Kubernetes API.
func (c *ClusterCache) Hits() int64 {
	if c == nil {
		return 0
	}
	return c.hits.Load()
}

// Misses returns the number of underlying Kubernetes API calls executed.
func (c *ClusterCache) Misses() int64 {
	if c == nil {
		return 0
	}
	return c.misses.Load()
}

func withScanCache(filterOpts *filters.Options) (*filters.Options, *ClusterCache) {
	if filterOpts == nil {
		filterOpts = filters.NewFilterOptions()
	}
	ctx := filterOpts.RequestContext()
	if existing := ClusterCacheFromContext(ctx); existing != nil {
		return filterOpts, existing
	}
	cache := NewClusterCache()
	return filterOpts.WithContext(WithClusterCache(ctx, cache)), cache
}

func ensureContextCache(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	if ClusterCacheFromContext(ctx) != nil {
		return ctx
	}
	return WithClusterCache(ctx, NewClusterCache())
}

func fetchCached[T any](ctx context.Context, key cacheKey, loader func() (T, error)) (T, error) {
	cache := ClusterCacheFromContext(ctx)
	if cache == nil {
		return loader()
	}

	cache.mu.Lock()
	entry, exists := cache.entries[key]
	if !exists {
		entry = &cacheEntry{}
		cache.entries[key] = entry
	}
	cache.mu.Unlock()

	var loaded bool
	entry.once.Do(func() {
		loaded = true
		cache.misses.Add(1)
		completed := false
		defer func() {
			if !completed {
				entry.err = errors.New("cluster cache loader panicked")
			}
		}()
		entry.value, entry.err = loader()
		completed = true
	})
	if !loaded {
		cache.hits.Add(1)
	}

	if entry.err != nil {
		var zero T
		return zero, entry.err
	}
	val, ok := entry.value.(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("cluster cache type mismatch for %s", key.resource)
	}
	return val, nil
}

func listNamespaces(ctx context.Context, clientset kubernetes.Interface) (*corev1.NamespaceList, error) {
	return fetchCached(ctx, cacheKey{resource: "namespaces"}, func() (*corev1.NamespaceList, error) {
		return clientset.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	})
}

func listPods(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*corev1.PodList, error) {
	return fetchCached(ctx, cacheKey{resource: "pods", namespace: namespace, labelSelector: labelSelector}, func() (*corev1.PodList, error) {
		return clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listDeployments(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*appsv1.DeploymentList, error) {
	return fetchCached(ctx, cacheKey{resource: "deployments", namespace: namespace, labelSelector: labelSelector}, func() (*appsv1.DeploymentList, error) {
		return clientset.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listStatefulSets(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*appsv1.StatefulSetList, error) {
	return fetchCached(ctx, cacheKey{resource: "statefulsets", namespace: namespace, labelSelector: labelSelector}, func() (*appsv1.StatefulSetList, error) {
		return clientset.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listReplicaSets(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*appsv1.ReplicaSetList, error) {
	return fetchCached(ctx, cacheKey{resource: "replicasets", namespace: namespace, labelSelector: labelSelector}, func() (*appsv1.ReplicaSetList, error) {
		return clientset.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listServices(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*corev1.ServiceList, error) {
	return fetchCached(ctx, cacheKey{resource: "services", namespace: namespace, labelSelector: labelSelector}, func() (*corev1.ServiceList, error) {
		return clientset.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listEndpointSlices(ctx context.Context, clientset kubernetes.Interface, namespace string) (*discoveryv1.EndpointSliceList, error) {
	return fetchCached(ctx, cacheKey{resource: "endpointslices", namespace: namespace}, func() (*discoveryv1.EndpointSliceList, error) {
		return clientset.DiscoveryV1().EndpointSlices(namespace).List(ctx, metav1.ListOptions{})
	})
}

func listIngresses(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*networkingv1.IngressList, error) {
	return fetchCached(ctx, cacheKey{resource: "ingresses", namespace: namespace, labelSelector: labelSelector}, func() (*networkingv1.IngressList, error) {
		return clientset.NetworkingV1().Ingresses(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listRoleBindings(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*rbacv1.RoleBindingList, error) {
	return fetchCached(ctx, cacheKey{resource: "rolebindings", namespace: namespace, labelSelector: labelSelector}, func() (*rbacv1.RoleBindingList, error) {
		return clientset.RbacV1().RoleBindings(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listClusterRoleBindings(ctx context.Context, clientset kubernetes.Interface, labelSelector string) (*rbacv1.ClusterRoleBindingList, error) {
	return fetchCached(ctx, cacheKey{resource: "clusterrolebindings", labelSelector: labelSelector}, func() (*rbacv1.ClusterRoleBindingList, error) {
		return clientset.RbacV1().ClusterRoleBindings().List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listClusterRoles(ctx context.Context, clientset kubernetes.Interface, labelSelector string) (*rbacv1.ClusterRoleList, error) {
	return fetchCached(ctx, cacheKey{resource: "clusterroles", labelSelector: labelSelector}, func() (*rbacv1.ClusterRoleList, error) {
		return clientset.RbacV1().ClusterRoles().List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listRoles(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*rbacv1.RoleList, error) {
	return fetchCached(ctx, cacheKey{resource: "roles", namespace: namespace, labelSelector: labelSelector}, func() (*rbacv1.RoleList, error) {
		return clientset.RbacV1().Roles(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listPersistentVolumes(ctx context.Context, clientset kubernetes.Interface, labelSelector string) (*corev1.PersistentVolumeList, error) {
	return fetchCached(ctx, cacheKey{resource: "persistentvolumes", labelSelector: labelSelector}, func() (*corev1.PersistentVolumeList, error) {
		return clientset.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listPersistentVolumeClaims(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*corev1.PersistentVolumeClaimList, error) {
	return fetchCached(ctx, cacheKey{resource: "persistentvolumeclaims", namespace: namespace, labelSelector: labelSelector}, func() (*corev1.PersistentVolumeClaimList, error) {
		return clientset.CoreV1().PersistentVolumeClaims(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listServiceAccounts(ctx context.Context, clientset kubernetes.Interface, namespace, labelSelector string) (*corev1.ServiceAccountList, error) {
	return fetchCached(ctx, cacheKey{resource: "serviceaccounts", namespace: namespace, labelSelector: labelSelector}, func() (*corev1.ServiceAccountList, error) {
		return clientset.CoreV1().ServiceAccounts(namespace).List(ctx, metav1.ListOptions{LabelSelector: labelSelector})
	})
}

func listNodes(ctx context.Context, clientset kubernetes.Interface) (*corev1.NodeList, error) {
	return fetchCached(ctx, cacheKey{resource: "nodes"}, func() (*corev1.NodeList, error) {
		return clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	})
}

func listCSIDrivers(ctx context.Context, clientset kubernetes.Interface) (*storagev1.CSIDriverList, error) {
	return fetchCached(ctx, cacheKey{resource: "csidrivers"}, func() (*storagev1.CSIDriverList, error) {
		return clientset.StorageV1().CSIDrivers().List(ctx, metav1.ListOptions{})
	})
}
