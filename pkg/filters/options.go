package filters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
)

// Options represents the flags and options for filtering unused Kubernetes resources.
type Options struct {
	// Context is propagated to Kubernetes API requests.
	Context context.Context
	// OlderThan is the minimum age of resources to be considered unused.
	OlderThan string
	// NewerThan is the maximum age of resources to be considered unused.
	NewerThan string
	// ExcludeLabels is a list of Kubernetes label selectors to exclude matching resources.
	// When IncludeLabels is set, ExcludeLabels is ignored and cleared by Modify.
	ExcludeLabels []string
	// IncludeLabels is a Kubernetes label selector to include matching resources.
	IncludeLabels string
	// ExcludeNamespaces is a list of namespaces to exclude.
	// When IncludeNamespaces is set, ExcludeNamespaces is ignored.
	ExcludeNamespaces []string
	// IncludeNamespaces is a list of namespaces to scan.
	IncludeNamespaces []string
	// IgnoreOwnerReferences skips any resource that has ownerReferences set.
	IgnoreOwnerReferences bool
	// SkipNamespaceValidation skips validating namespace existence via API calls.
	// Requires IncludeNamespaces to be set.
	SkipNamespaceValidation bool

	compileMu         sync.RWMutex
	compiled          bool
	compiledExcludes  []labels.Selector
	compiledOlderThan time.Duration
	compiledNewerThan time.Duration
	hasOlderThan      bool
	hasNewerThan      bool
	compiledErr       error
}

// RequestContext returns the configured context or context.Background() if nil.
func (o *Options) RequestContext() context.Context {
	if o != nil && o.Context != nil {
		return o.Context
	}
	return context.Background()
}

// WithContext returns a shallow copy of Options using ctx without copying mutex state.
func (o *Options) WithContext(ctx context.Context) *Options {
	if o == nil {
		return &Options{Context: ctx}
	}
	o.compileMu.RLock()
	clone := &Options{
		Context:                 ctx,
		OlderThan:               o.OlderThan,
		NewerThan:               o.NewerThan,
		ExcludeLabels:           o.ExcludeLabels,
		IncludeLabels:           o.IncludeLabels,
		ExcludeNamespaces:       o.ExcludeNamespaces,
		IncludeNamespaces:       o.IncludeNamespaces,
		IgnoreOwnerReferences:   o.IgnoreOwnerReferences,
		SkipNamespaceValidation: o.SkipNamespaceValidation,
		compiled:                o.compiled,
		compiledExcludes:        o.compiledExcludes,
		compiledOlderThan:       o.compiledOlderThan,
		compiledNewerThan:       o.compiledNewerThan,
		hasOlderThan:            o.hasOlderThan,
		hasNewerThan:            o.hasNewerThan,
		compiledErr:             o.compiledErr,
	}
	o.compileMu.RUnlock()
	return clone
}

// NewFilterOptions returns a new Options instance with default values.
func NewFilterOptions() *Options {
	return &Options{}
}

// Compile parses and caches label selectors and age durations once.
func (o *Options) Compile() error {
	if o == nil {
		return nil
	}
	o.compileMu.Lock()
	defer o.compileMu.Unlock()
	return o.compileLocked()
}

func (o *Options) compileLocked() error {
	o.compiled = false
	o.compiledExcludes = nil
	o.compiledOlderThan = 0
	o.compiledNewerThan = 0
	o.hasOlderThan = false
	o.hasNewerThan = false
	o.compiledErr = nil

	if o.OlderThan != "" && o.NewerThan != "" {
		o.compiledErr = errors.New("invalid flags: older-than and newer-than cannot be used together")
		o.compiled = true
		return o.compiledErr
	}

	if o.SkipNamespaceValidation && len(o.IncludeNamespaces) == 0 {
		o.compiledErr = errors.New("--skip-namespace-validation requires --include-namespaces to be set")
		o.compiled = true
		return o.compiledErr
	}

	if o.IncludeLabels != "" {
		if _, err := labels.Parse(o.IncludeLabels); err != nil {
			o.compiledErr = fmt.Errorf("invalid --include-labels selector %q: %w", o.IncludeLabels, err)
			o.compiled = true
			return o.compiledErr
		}
	}

	if len(o.ExcludeLabels) > 0 {
		selectors := make([]labels.Selector, 0, len(o.ExcludeLabels))
		for _, labelStr := range o.ExcludeLabels {
			if strings.TrimSpace(labelStr) == "" {
				o.compiledErr = errors.New("invalid empty label selector in --exclude-labels")
				o.compiled = true
				return o.compiledErr
			}
			sel, err := labels.Parse(labelStr)
			if err != nil {
				o.compiledErr = fmt.Errorf("invalid --exclude-labels selector %q: %w", labelStr, err)
				o.compiled = true
				return o.compiledErr
			}
			selectors = append(selectors, sel)
		}
		o.compiledExcludes = selectors
	}

	if o.OlderThan != "" {
		olderThan, err := time.ParseDuration(o.OlderThan)
		if err != nil {
			o.compiledErr = err
			o.compiled = true
			return err
		}
		if olderThan < 0 {
			o.compiledErr = errors.New("OlderThan must be a non-negative duration")
			o.compiled = true
			return o.compiledErr
		}
		o.compiledOlderThan = olderThan
		o.hasOlderThan = true
	}

	if o.NewerThan != "" {
		newerThan, err := time.ParseDuration(o.NewerThan)
		if err != nil {
			o.compiledErr = err
			o.compiled = true
			return err
		}
		if newerThan < 0 {
			o.compiledErr = errors.New("NewerThan must be a non-negative duration")
			o.compiled = true
			return o.compiledErr
		}
		o.compiledNewerThan = newerThan
		o.hasNewerThan = true
	}

	o.compiled = true
	return nil
}

func (o *Options) ensureCompiled() error {
	o.compileMu.RLock()
	if o.compiled {
		err := o.compiledErr
		o.compileMu.RUnlock()
		return err
	}
	o.compileMu.RUnlock()

	o.compileMu.Lock()
	defer o.compileMu.Unlock()
	if o.compiled {
		return o.compiledErr
	}
	return o.compileLocked()
}

func (o *Options) excludeSelectors() ([]labels.Selector, error) {
	if err := o.ensureCompiled(); err != nil {
		return nil, err
	}
	o.compileMu.RLock()
	selectors := o.compiledExcludes
	o.compileMu.RUnlock()
	return selectors, nil
}

func (o *Options) ageBounds() (older time.Duration, hasOlder bool, newer time.Duration, hasNewer bool, err error) {
	if err = o.ensureCompiled(); err != nil {
		return 0, false, 0, false, err
	}
	o.compileMu.RLock()
	older = o.compiledOlderThan
	hasOlder = o.hasOlderThan
	newer = o.compiledNewerThan
	hasNewer = o.hasNewerThan
	o.compileMu.RUnlock()
	return older, hasOlder, newer, hasNewer, nil
}

// Validate validates and precompiles all filter options.
func (o *Options) Validate() error {
	return o.Compile()
}

// Modify normalizes mutually exclusive options.
func (o *Options) Modify() {
	o.compileMu.Lock()
	defer o.compileMu.Unlock()
	o.modifyLabels()
	o.compiled = false
}

// ResolveNamespaces resolves the target namespaces freshly from the cluster without
// retaining a permanent process-wide cache across scrapes.
func (o *Options) ResolveNamespaces(clientset kubernetes.Interface) ([]string, error) {
	namespacesMap := make(map[string]bool)
	includeNamespaces := slices.Clone(o.IncludeNamespaces)
	excludeNamespaces := slices.Clone(o.ExcludeNamespaces)

	if len(includeNamespaces) > 0 && len(excludeNamespaces) > 0 {
		fmt.Fprintf(os.Stderr, "Exclude namespaces can't be used together with include namespaces. Ignoring --exclude-namespaces (-e) flag\n")
		excludeNamespaces = nil
	}

	if len(includeNamespaces) > 0 {
		slices.Sort(includeNamespaces)
		includeNamespaces = slices.Compact(includeNamespaces)

		if o.SkipNamespaceValidation {
			fmt.Fprintf(os.Stderr, "Warning: skipping namespace validation for %s; nonexistent namespaces will surface as \"not found\" errors\n", strings.Join(includeNamespaces, ", "))
			for _, ns := range includeNamespaces {
				namespacesMap[ns] = true
			}
		} else {
			for _, ns := range includeNamespaces {
				_, err := clientset.CoreV1().Namespaces().Get(o.RequestContext(), ns, metav1.GetOptions{})
				if err == nil {
					namespacesMap[ns] = true
				} else {
					fmt.Fprintf(os.Stderr, "namespace [%s] not found\n", ns)
				}
			}
		}
	} else if o.SkipNamespaceValidation {
		return nil, errors.New("--skip-namespace-validation requires --include-namespaces to be set")
	} else {
		namespaceList, err := clientset.CoreV1().Namespaces().List(o.RequestContext(), metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("failed to retrieve namespaces: %w", err)
		}

		for _, ns := range namespaceList.Items {
			namespacesMap[ns.Name] = true
		}
		for _, ns := range excludeNamespaces {
			if _, exists := namespacesMap[ns]; exists {
				namespacesMap[ns] = false
			}
		}
	}

	namespaces := make([]string, 0, len(namespacesMap))
	for ns, included := range namespacesMap {
		if included {
			namespaces = append(namespaces, ns)
		}
	}
	slices.Sort(namespaces)
	return namespaces, nil
}

// Namespaces resolves target namespaces freshly on each call.
func (o *Options) Namespaces(clientset kubernetes.Interface) []string {
	namespaces, err := o.ResolveNamespaces(clientset)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return nil
	}
	return namespaces
}

func (o *Options) modifyLabels() {
	if o.IncludeLabels != "" {
		if len(o.ExcludeLabels) > 0 {
			fmt.Fprintf(os.Stderr, "Exclude labels can't be used together with include labels. Ignoring --exclude-labels (-l) flag\n")
		}
		o.ExcludeLabels = nil
	}
}
