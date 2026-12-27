package filters

import (
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestLabelFilter(t *testing.T) {
	type args struct {
		object runtime.Object
		opts   *Options
	}
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Labels: map[string]string{
				"foo": "bar",
				"app": "test",
			},
		},
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "don't have exclude label",
			args: args{
				object: node,
				opts: &Options{
					ExcludeLabels: []string{"foo=barbar"},
				},
			},
			want: false,
		},
		{
			name: "have exclude label",
			args: args{
				object: node,
				opts: &Options{
					ExcludeLabels: []string{"foo=bar"},
				},
			},
			want: true,
		},
		{
			name: "set-based selector matches",
			args: args{
				object: node,
				opts: &Options{
					ExcludeLabels: []string{"app in (test,prod)"},
				},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		got := LabelFilter(tt.args.object, tt.args.opts)
		if got != tt.want {
			t.Errorf("%s LabelFilter() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestAgeFilter(t *testing.T) {
	type args struct {
		object runtime.Object
		opts   *Options
	}
	now := time.Now()
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "not older than 3h",
			args: args{
				object: &corev1.Node{
					ObjectMeta: metav1.ObjectMeta{
						CreationTimestamp: metav1.Time{Time: now},
					},
				},
				opts: &Options{
					NewerThan: "3h",
				},
			},
			want: false,
		},
		{
			name: "more than 3h",
			args: args{
				object: &corev1.Node{
					ObjectMeta: metav1.ObjectMeta{
						CreationTimestamp: metav1.Time{Time: now.Add(-4 * time.Hour)},
					},
				},
				opts: &Options{
					OlderThan: "3h",
				},
			},
			want: false,
		},
		{
			name: "two flags are provided",
			args: args{
				object: &corev1.Node{
					ObjectMeta: metav1.ObjectMeta{
						CreationTimestamp: metav1.Time{Time: now.Add(-4 * time.Hour)},
					},
				},
				opts: &Options{
					NewerThan: "3h",
					OlderThan: "2h",
				},
			},
			want: false,
		},
	}
	for _, tt := range tests {
		got := AgeFilter(tt.args.object, tt.args.opts)
		if got != tt.want {
			t.Errorf("%s HasIncludedAge() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestKorLabelFilterAndUsageOverridePrecedence(t *testing.T) {
	tests := []struct {
		name        string
		labels      map[string]string
		annotations map[string]string
		want        UsageOverride
		wantFilter  bool
	}{
		{
			name:       "no labels or annotations",
			labels:     map[string]string{"foo": "bar"},
			want:       UsageOverrideNone,
			wantFilter: false,
		},
		{
			name:       "legacy kor/used label true",
			labels:     map[string]string{"kor/used": "true"},
			want:       UsageOverrideUsed,
			wantFilter: true,
		},
		{
			name:       "legacy kor/used label false",
			labels:     map[string]string{"kor/used": "false"},
			want:       UsageOverrideUnused,
			wantFilter: false,
		},
		{
			name:        "legacy kor/used annotation true",
			annotations: map[string]string{"kor/used": "true"},
			want:        UsageOverrideUsed,
			wantFilter:  true,
		},
		{
			name:        "legacy kor/used annotation false",
			annotations: map[string]string{"kor/used": "false"},
			want:        UsageOverrideUnused,
			wantFilter:  false,
		},
		{
			name:       "korvus/used label true",
			labels:     map[string]string{"korvus/used": "true"},
			want:       UsageOverrideUsed,
			wantFilter: true,
		},
		{
			name:        "korvus/used annotation true",
			annotations: map[string]string{"korvus/used": "true"},
			want:        UsageOverrideUsed,
			wantFilter:  true,
		},
		{
			name:        "korvus/used label overrides korvus/used annotation",
			labels:      map[string]string{"korvus/used": "false"},
			annotations: map[string]string{"korvus/used": "true"},
			want:        UsageOverrideUnused,
			wantFilter:  false,
		},
		{
			name:        "korvus/used annotation overrides legacy kor/used label",
			labels:      map[string]string{"kor/used": "false"},
			annotations: map[string]string{"korvus/used": "true"},
			want:        UsageOverrideUsed,
			wantFilter:  true,
		},
		{
			name:        "legacy kor/used label overrides legacy kor/used annotation",
			labels:      map[string]string{"kor/used": "false"},
			annotations: map[string]string{"kor/used": "true"},
			want:        UsageOverrideUnused,
			wantFilter:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj := &corev1.ConfigMap{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      tt.labels,
					Annotations: tt.annotations,
				},
			}
			if got := GetUsageOverride(obj); got != tt.want {
				t.Errorf("GetUsageOverride() = %v, want %v", got, tt.want)
			}
			if got := KorLabelFilter(obj, nil); got != tt.wantFilter {
				t.Errorf("KorLabelFilter() = %v, want %v", got, tt.wantFilter)
			}
			if IsMarkedUsed(obj) != (tt.want == UsageOverrideUsed) {
				t.Errorf("IsMarkedUsed() mismatch")
			}
			if IsMarkedUnused(obj) != (tt.want == UsageOverrideUnused) {
				t.Errorf("IsMarkedUnused() mismatch")
			}
		})
	}
}
