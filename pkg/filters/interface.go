package filters

import (
	"k8s.io/apimachinery/pkg/runtime"
)

// FilterFunc evaluates a Kubernetes object against filter options.
// Returning true excludes the resource from unused reporting.
type FilterFunc func(object runtime.Object, opts *Options) bool

// Framework evaluates registered filters against Kubernetes objects.
type Framework interface {
	// Run runs all enabled filters in the framework against the configured object.
	// If the resource should be skipped, Run returns true.
	Run(opts *Options, disable ...string) (bool, error)
	// RunObject runs all enabled filters against object directly without copying the framework.
	RunObject(object runtime.Object, opts *Options, disable ...string) (bool, error)
	// AddFilter returns a copy of the framework with an additional filter registered.
	AddFilter(name string, f FilterFunc) Framework
	// SetRegistry returns a framework using the provided registry.
	SetRegistry(r Registry) Framework
	// SetObject returns a framework bound to object without copying the registry.
	SetObject(object runtime.Object) Framework
	// RunFilter runs a single named filter in the framework.
	// If the filter name is not found, it returns true.
	RunFilter(name string, opts *Options) (bool, error)
}
