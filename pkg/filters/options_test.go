package filters

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
)

func TestNewFilterOptions(t *testing.T) {
	opts := NewFilterOptions()

	if opts.OlderThan != "" {
		t.Errorf("OlderThan = %q, want empty", opts.OlderThan)
	}
	if opts.NewerThan != "" {
		t.Errorf("NewerThan = %q, want empty", opts.NewerThan)
	}
	if opts.IncludeLabels != "" {
		t.Errorf("IncludeLabels = %q, want empty", opts.IncludeLabels)
	}
	if len(opts.ExcludeLabels) != 0 {
		t.Errorf("ExcludeLabels = %v, want empty", opts.ExcludeLabels)
	}
}

func TestOptionsValidate(t *testing.T) {
	tests := []struct {
		name    string
		opts    *Options
		wantErr bool
	}{
		{
			name: "empty options",
			opts: &Options{},
		},
		{
			name: "valid older-than and exclude labels",
			opts: &Options{
				OlderThan:     "1h",
				ExcludeLabels: []string{"app=test", "env!=prod", "tier in (web,api)"},
			},
		},
		{
			name: "valid newer-than and set-based include labels",
			opts: &Options{
				NewerThan:     "30m",
				IncludeLabels: "app notin (a,b)",
			},
		},
		{
			name: "older-than and newer-than conflict",
			opts: &Options{
				OlderThan: "1h",
				NewerThan: "30m",
			},
			wantErr: true,
		},
		{
			name:    "invalid exclude label syntax",
			opts:    &Options{ExcludeLabels: []string{"=bad"}},
			wantErr: true,
		},
		{
			name:    "invalid include label syntax",
			opts:    &Options{IncludeLabels: "app in ("},
			wantErr: true,
		},
		{
			name:    "invalid older-than duration",
			opts:    &Options{OlderThan: "not-a-duration"},
			wantErr: true,
		},
		{
			name:    "negative older-than",
			opts:    &Options{OlderThan: "-1h"},
			wantErr: true,
		},
		{
			name:    "invalid newer-than duration",
			opts:    &Options{NewerThan: "not-a-duration"},
			wantErr: true,
		},
		{
			name:    "negative newer-than",
			opts:    &Options{NewerThan: "-30m"},
			wantErr: true,
		},
		{
			name:    "skip namespace validation without include namespaces",
			opts:    &Options{SkipNamespaceValidation: true},
			wantErr: true,
		},
		{
			name: "skip namespace validation with include namespaces",
			opts: &Options{
				SkipNamespaceValidation: true,
				IncludeNamespaces:       []string{"default"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.opts.Validate(); (err != nil) != tt.wantErr {
				t.Errorf("Validate() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestOptionsModify(t *testing.T) {
	tests := []struct {
		name string
		opts *Options
		want []string
	}{
		{
			name: "include labels takes precedence over exclude labels",
			opts: &Options{
				IncludeLabels: "app=test",
				ExcludeLabels: []string{"app!=test"},
			},
			want: nil,
		},
		{
			name: "exclude labels are kept without include labels",
			opts: &Options{
				ExcludeLabels: []string{"app!=test"},
			},
			want: []string{"app!=test"},
		},
		{
			name: "include labels only",
			opts: &Options{
				IncludeLabels: "app=test",
			},
			want: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.opts.Modify()
			if !reflect.DeepEqual(tt.opts.ExcludeLabels, tt.want) {
				t.Errorf("Modify() excluded labels = %v, want %v", tt.opts.ExcludeLabels, tt.want)
			}
		})
	}
}

func TestOptionsNamespaces(t *testing.T) {
	clientset := fake.NewClientset()
	for _, name := range []string{"default", "kube-system", "app-ns"} {
		_, err := clientset.CoreV1().Namespaces().Create(context.TODO(), &corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{Name: name},
		}, metav1.CreateOptions{})
		if err != nil {
			t.Fatalf("failed to create namespace %s: %v", name, err)
		}
	}

	tests := []struct {
		name string
		opts *Options
		want []string
	}{
		{
			name: "no filters returns all namespaces",
			opts: &Options{},
			want: []string{"app-ns", "default", "kube-system"},
		},
		{
			name: "include namespaces deduplicates and orders",
			opts: &Options{
				IncludeNamespaces: []string{"kube-system", "default", "default"},
			},
			want: []string{"default", "kube-system"},
		},
		{
			name: "include namespaces ignores missing",
			opts: &Options{
				IncludeNamespaces: []string{"default", "does-not-exist"},
			},
			want: []string{"default"},
		},
		{
			name: "exclude namespaces filters from all",
			opts: &Options{
				ExcludeNamespaces: []string{"default"},
			},
			want: []string{"app-ns", "kube-system"},
		},
		{
			name: "include namespaces wins over exclude",
			opts: &Options{
				IncludeNamespaces: []string{"default", "kube-system"},
				ExcludeNamespaces: []string{"kube-system"},
			},
			want: []string{"default", "kube-system"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.opts.Namespaces(clientset)
			sort.Strings(got)
			sort.Strings(tt.want)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Namespaces() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestOptionsNamespacesRefreshesAcrossCalls(t *testing.T) {
	clientset := fake.NewClientset(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "ns-a"}})
	opts := &Options{}

	first := opts.Namespaces(clientset)
	if !reflect.DeepEqual(first, []string{"ns-a"}) {
		t.Fatalf("first Namespaces() = %v, want [ns-a]", first)
	}

	if _, err := clientset.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{Name: "ns-b"},
	}, metav1.CreateOptions{}); err != nil {
		t.Fatalf("failed to create ns-b: %v", err)
	}

	second := opts.Namespaces(clientset)
	if !reflect.DeepEqual(second, []string{"ns-a", "ns-b"}) {
		t.Fatalf("second Namespaces() = %v, want [ns-a ns-b]", second)
	}
}

func TestNamespacesPropagatesCancellation(t *testing.T) {
	requestStarted := make(chan struct{})
	requestCanceled := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(requestStarted)
		<-r.Context().Done()
		close(requestCanceled)
	}))
	defer server.Close()

	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: server.URL})
	if err != nil {
		t.Fatalf("failed to create clientset: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := &Options{Context: ctx}
	done := make(chan struct{})
	go func() {
		opts.Namespaces(clientset)
		close(done)
	}()

	select {
	case <-requestStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("namespace list request did not start")
	}
	cancel()

	select {
	case <-requestCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("namespace list request did not receive cancellation")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("namespace listing did not return after cancellation")
	}
}
