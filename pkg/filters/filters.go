package filters

import (
	"errors"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	LabelFilterName    = "label"
	AgeFilterName      = "age"
	KorLabelFilterName = "korlabel"
)

// KorLabelFilter filters out resources explicitly marked as used via korvus/used or kor/used.
func KorLabelFilter(object runtime.Object, opts *Options) bool {
	if meta, ok := object.(metav1.Object); ok {
		return IsMarkedUsed(meta)
	}
	return false
}

// LabelFilter filters out resources whose labels match any configured exclude selector.
func LabelFilter(object runtime.Object, opts *Options) bool {
	if opts == nil || len(opts.ExcludeLabels) == 0 {
		return false
	}
	meta, ok := object.(metav1.Object)
	if !ok {
		return false
	}
	selectors, err := opts.excludeSelectors()
	if err != nil || len(selectors) == 0 {
		return false
	}
	labelSet := labels.Set(meta.GetLabels())
	for _, exclude := range selectors {
		if exclude.Matches(labelSet) {
			return true
		}
	}
	return false
}

// AgeFilter filters out resources whose age falls outside the configured older-than/newer-than window.
func AgeFilter(object runtime.Object, opts *Options) bool {
	if opts == nil || (opts.OlderThan == "" && opts.NewerThan == "") {
		return false
	}
	if meta, ok := object.(metav1.Object); ok {
		if has, err := HasIncludedAge(meta.GetCreationTimestamp(), opts); err == nil {
			return !has
		}
	}
	return false
}

// HasExcludedLabel parses the excluded selectors and reports whether resourcelabels match any of them.
func HasExcludedLabel(resourcelabels map[string]string, excludeSelector []string) (bool, error) {
	if len(excludeSelector) == 0 {
		return false, nil
	}

	excludes := make([]labels.Selector, 0, len(excludeSelector))
	for _, labelStr := range excludeSelector {
		exclude, err := labels.Parse(labelStr)
		if err != nil {
			return false, err
		}
		excludes = append(excludes, exclude)
	}

	labelSet := labels.Set(resourcelabels)
	for _, exclude := range excludes {
		if exclude.Matches(labelSet) {
			return true, nil
		}
	}
	return false, nil
}

// HasIncludedAge checks whether a resource creation timestamp falls within the configured age bounds.
func HasIncludedAge(creationTime metav1.Time, filterOpts *Options) (bool, error) {
	if filterOpts == nil || (filterOpts.OlderThan == "" && filterOpts.NewerThan == "") {
		return true, nil
	}
	if filterOpts.OlderThan != "" && filterOpts.NewerThan != "" {
		return false, errors.New("invalid flags: older-than and newer-than cannot be used together")
	}

	olderThan, hasOlder, newerThan, hasNewer, err := filterOpts.ageBounds()
	if err != nil {
		return false, err
	}
	if hasOlder {
		return time.Since(creationTime.Time) > olderThan, nil
	}
	if hasNewer {
		return time.Since(creationTime.Time) < newerThan, nil
	}

	return true, nil
}
