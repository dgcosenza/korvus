package filters

import "testing"

func FuzzOptionsCompile(f *testing.F) {
	f.Add("7d", "", "app=demo", "env=prod", "default", false)
	f.Add("", "24h", "tier in (frontend,backend)", "", "kube-system", true)
	f.Add("invalid", "", "", "bad==label==", "", false)
	f.Add("1h", "2h", "", "", "", false)
	f.Add("", "", "a=b,c!=d", "x=y", "ns-1", false)

	f.Fuzz(func(t *testing.T, olderThan, newerThan, includeLabels, excludeLabel, includeNS string, skipNS bool) {
		opts := &Options{
			OlderThan:               olderThan,
			NewerThan:               newerThan,
			IncludeLabels:           includeLabels,
			SkipNamespaceValidation: skipNS,
		}
		if excludeLabel != "" {
			opts.ExcludeLabels = []string{excludeLabel}
		}
		if includeNS != "" {
			opts.IncludeNamespaces = []string{includeNS}
		}

		err1 := opts.Compile()
		err2 := opts.Compile()

		if (err1 == nil) != (err2 == nil) {
			t.Fatalf("Compile() error presence was not idempotent: first=%v second=%v", err1, err2)
		}
		if olderThan != "" && newerThan != "" && err1 == nil {
			t.Fatalf("Compile() accepted mutually exclusive OlderThan=%q and NewerThan=%q", olderThan, newerThan)
		}
		if skipNS && includeNS == "" && err1 == nil {
			t.Fatalf("Compile() accepted SkipNamespaceValidation without IncludeNamespaces")
		}
	})
}
