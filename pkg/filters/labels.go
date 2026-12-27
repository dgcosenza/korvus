package filters

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

const (
	// UsedLabelKey is the primary Korvus label/annotation key to override usage detection.
	UsedLabelKey = "korvus/used"
	// LegacyUsedLabelKey is the backward-compatible legacy Kor label/annotation key.
	LegacyUsedLabelKey = "kor/used"
)

// UsageOverride represents an explicit user override on a Kubernetes resource.
type UsageOverride int

const (
	UsageOverrideNone UsageOverride = iota
	UsageOverrideUsed
	UsageOverrideUnused
)

func parseUsageOverrideValue(val string) (UsageOverride, bool) {
	switch val {
	case "true":
		return UsageOverrideUsed, true
	case "false":
		return UsageOverrideUnused, true
	default:
		return UsageOverrideNone, false
	}
}

// GetUsageOverride returns the explicit usage override for a Kubernetes object
// following strict precedence:
//  1. Label korvus/used
//  2. Annotation korvus/used
//  3. Legacy label kor/used
//  4. Legacy annotation kor/used
func GetUsageOverride(obj metav1.Object) UsageOverride {
	if obj == nil {
		return UsageOverrideNone
	}
	objLabels := obj.GetLabels()
	objAnnotations := obj.GetAnnotations()

	if v, ok := parseUsageOverrideValue(objLabels[UsedLabelKey]); ok {
		return v
	}
	if v, ok := parseUsageOverrideValue(objAnnotations[UsedLabelKey]); ok {
		return v
	}
	if v, ok := parseUsageOverrideValue(objLabels[LegacyUsedLabelKey]); ok {
		return v
	}
	if v, ok := parseUsageOverrideValue(objAnnotations[LegacyUsedLabelKey]); ok {
		return v
	}
	return UsageOverrideNone
}

// IsMarkedUsed reports whether the object is explicitly marked as in-use via
// korvus/used or legacy kor/used labels or annotations.
func IsMarkedUsed(obj metav1.Object) bool {
	return GetUsageOverride(obj) == UsageOverrideUsed
}

// IsMarkedUnused reports whether the object is explicitly marked as unused via
// korvus/used or legacy kor/used labels or annotations.
func IsMarkedUnused(obj metav1.Object) bool {
	return GetUsageOverride(obj) == UsageOverrideUnused
}
