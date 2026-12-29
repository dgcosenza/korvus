package korvus

import (
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/common"
)

func TestShouldSkipKubeInitialization(t *testing.T) {
	cases := []struct {
		name       string
		cmdName    string
		parentName string
		expected   bool
	}{
		{name: "version command", cmdName: "version", expected: true},
		{name: "help command", cmdName: "help", expected: true},
		{name: "completion command", cmdName: "completion", expected: true},
		{name: "bash completion child", cmdName: "bash", parentName: "completion", expected: true},
		{name: "zsh completion child", cmdName: "zsh", parentName: "completion", expected: true},
		{name: "fish completion child", cmdName: "fish", parentName: "completion", expected: true},
		{name: "powershell completion child", cmdName: "powershell", parentName: "completion", expected: true},
		{name: "bash standalone", cmdName: "bash", expected: true},
		{name: "zsh standalone", cmdName: "zsh", expected: true},
		{name: "resource command", cmdName: "configmaps", parentName: "korvus", expected: false},
		{name: "all command", cmdName: "all", expected: false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd := &cobra.Command{Use: c.cmdName}
			if c.parentName != "" {
				parent := &cobra.Command{Use: c.parentName}
				parent.AddCommand(cmd)
			}

			got := shouldSkipKubeInitialization(cmd)
			if got != c.expected {
				t.Errorf("Expected %v, got %v", c.expected, got)
			}
		})
	}
}

func TestExecName(t *testing.T) {
	if name := execName(); name != "korvus" {
		t.Errorf("Expected korvus, got %s", name)
	}
}

func TestValidateGlobalFlags(t *testing.T) {
	origOutput := outputFormat
	origOpts := opts
	origTimeout := scanTimeout
	origQPS := kubeQPS
	origBurst := kubeBurst
	t.Cleanup(func() {
		outputFormat = origOutput
		opts = origOpts
		scanTimeout = origTimeout
		kubeQPS = origQPS
		kubeBurst = origBurst
	})

	resetValid := func() {
		outputFormat = "table"
		opts = common.Opts{GroupBy: "namespace"}
		scanTimeout = 5 * time.Minute
		kubeQPS = 50
		kubeBurst = 100
	}

	tests := []struct {
		name    string
		cmd     *cobra.Command
		mutate  func()
		wantErr bool
	}{
		{
			name:   "valid defaults",
			cmd:    allCmd,
			mutate: func() {},
		},
		{
			name:    "invalid output format",
			cmd:     allCmd,
			mutate:  func() { outputFormat = "xml" },
			wantErr: true,
		},
		{
			name:    "invalid group-by",
			cmd:     allCmd,
			mutate:  func() { opts.GroupBy = "kind" },
			wantErr: true,
		},
		{
			name:    "non-positive timeout",
			cmd:     allCmd,
			mutate:  func() { scanTimeout = 0 },
			wantErr: true,
		},
		{
			name:    "negative concurrency",
			cmd:     allCmd,
			mutate:  func() { opts.Concurrency = -1 },
			wantErr: true,
		},
		{
			name:    "non-positive kube-qps",
			cmd:     allCmd,
			mutate:  func() { kubeQPS = 0 },
			wantErr: true,
		},
		{
			name:    "non-positive kube-burst",
			cmd:     allCmd,
			mutate:  func() { kubeBurst = 0 },
			wantErr: true,
		},
		{
			name:    "disallowed slack webhook host",
			cmd:     allCmd,
			mutate:  func() { opts.WebhookURL = "https://evil.example.com/hook" },
			wantErr: true,
		},
		{
			name: "custom slack webhook host allowed with opt-in",
			cmd:  allCmd,
			mutate: func() {
				opts.WebhookURL = "https://proxy.corp.example.com/hook"
				opts.SlackAllowCustomWebhookHost = true
			},
			wantErr: false,
		},
		{
			name:    "delete disallowed in exporter mode",
			cmd:     exporterCmd,
			mutate:  func() { opts.DeleteFlag = true },
			wantErr: true,
		},
		{
			name:    "conflicting exporter metrics path rejected",
			cmd:     exporterCmd,
			mutate:  func() { opts.ExporterMetricsPath = "/healthz" },
			wantErr: true,
		},
		{
			name:    "malformed exporter metrics path rejected",
			cmd:     exporterCmd,
			mutate:  func() { opts.ExporterMetricsPath = "/metrics/{wild}" },
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resetValid()
			tc.mutate()
			err := validateGlobalFlags(tc.cmd)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateGlobalFlags() err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}
