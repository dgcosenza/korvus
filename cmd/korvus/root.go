package korvus

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/common"
	"github.com/dgcosenza/korvus/pkg/filters"
	"github.com/dgcosenza/korvus/pkg/korvus"
	"github.com/dgcosenza/korvus/pkg/utils"
)

func execName() string {
	n := "korvus"
	if strings.HasPrefix(filepath.Base(os.Args[0]), "kubectl-") {
		return "kubectl-" + n
	}
	return n
}

var (
	outputFormat  string
	kubeconfig    string
	scanTimeout   time.Duration
	kubeQPS       float32
	kubeBurst     int
	opts          common.Opts
	filterOptions = filters.NewFilterOptions()
	kubeClients   *korvus.Clients
	scanCancel    context.CancelFunc
)

var rootCmd = &cobra.Command{
	Use:           execName(),
	Short:         "korvus - a CLI to discover unused Kubernetes resources",
	Long:          "korvus is a fast, hardened CLI and Prometheus exporter to discover unused Kubernetes resources.",
	Args:          cobra.MinimumNArgs(1),
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		if shouldSkipKubeInitialization(cmd) {
			return nil
		}

		// Read Slack secrets from environment variables only when CLI flags are not set.
		// Never apply os.ExpandEnv to flag or environment values.
		if !cmd.Flags().Changed("slack-webhook-url") && opts.WebhookURL == "" {
			opts.WebhookURL = os.Getenv("SLACK_WEBHOOK_URL")
		}
		if !cmd.Flags().Changed("slack-auth-token") && opts.Token == "" {
			opts.Token = os.Getenv("SLACK_AUTH_TOKEN")
		}

		if err := validateGlobalFlags(cmd); err != nil {
			return err
		}

		filterOptions.Modify()
		if err := filterOptions.Validate(); err != nil {
			return err
		}

		opts.ScrapeTimeout = int64(scanTimeout)

		baseCtx := cmd.Context()
		if baseCtx == nil {
			baseCtx = context.Background()
		}

		// Do not apply the one-shot scan timeout to long-running exporter mode
		// or interactive --delete confirmation prompts.
		if cmd.Name() == "exporter" || (opts.DeleteFlag && !opts.NoInteractive) {
			filterOptions.Context = baseCtx
		} else {
			ctx, cancel := context.WithTimeout(baseCtx, scanTimeout)
			scanCancel = cancel
			filterOptions.Context = ctx
		}

		clients, err := korvus.NewClients(korvus.ClientOptions{
			Kubeconfig: kubeconfig,
			QPS:        kubeQPS,
			Burst:      kubeBurst,
			Timeout:    scanTimeout,
		})
		if err != nil {
			return err
		}
		kubeClients = clients

		if opts.ClusterName == "" {
			opts.ClusterName = korvus.GetClusterName(kubeconfig)
		}

		initKindsList(kubeClients)
		return nil
	},
	PersistentPostRun: func(cmd *cobra.Command, args []string) {
		if scanCancel != nil {
			scanCancel()
			scanCancel = nil
		}
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		resourceNames := args[0]

		response, err := korvus.GetUnusedMulti(
			resourceNames,
			filterOptions,
			kubeClients.Clientset,
			kubeClients.APIExtClient,
			kubeClients.DynamicClient,
			outputFormat,
			opts,
		)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func validateGlobalFlags(cmd *cobra.Command) error {
	switch outputFormat {
	case "table", "json", "yaml":
	default:
		return fmt.Errorf("invalid --output format %q: must be one of table, json, yaml", outputFormat)
	}

	switch opts.GroupBy {
	case "namespace", "resource":
	default:
		return fmt.Errorf("invalid --group-by value %q: must be one of namespace, resource", opts.GroupBy)
	}

	if scanTimeout <= 0 {
		return fmt.Errorf("invalid --timeout %s: must be positive", scanTimeout)
	}
	if opts.Concurrency < 0 {
		return fmt.Errorf("invalid --concurrency %d: must be non-negative", opts.Concurrency)
	}
	if kubeQPS <= 0 {
		return fmt.Errorf("invalid --kube-qps %v: must be positive", kubeQPS)
	}
	if kubeBurst <= 0 {
		return fmt.Errorf("invalid --kube-burst %d: must be positive", kubeBurst)
	}

	if opts.WebhookURL != "" {
		if err := utils.ValidateSlackWebhookURL(opts.WebhookURL, opts.SlackAllowCustomWebhookHost); err != nil {
			return err
		}
	}

	if cmd != nil && cmd.Name() == "exporter" {
		if opts.DeleteFlag {
			return fmt.Errorf("cannot use --delete in exporter mode")
		}
		if _, err := korvus.ValidateExporterMetricsPath(opts.ExporterMetricsPath); err != nil {
			return err
		}
	}

	return nil
}

func printCommandOutput(response string) {
	utils.PrintLogo(outputFormat, opts.ClusterName, opts.Quiet)
	fmt.Println(response)
}

func init() {
	initFlags()
	addFilterOptionsFlag(rootCmd, filterOptions)
}

func initKindsList(clients *korvus.Clients) {
	if korvus.ResourceKindList == nil && clients != nil && clients.Clientset != nil {
		if kinds, err := korvus.GetResourceKinds(clients.Clientset); err == nil {
			korvus.ResourceKindList = kinds
		}
	}
}

func initFlags() {
	rootCmd.PersistentFlags().StringVarP(&kubeconfig, "kubeconfig", "k", "", "Path to kubeconfig file (optional)")
	rootCmd.PersistentFlags().StringVarP(&outputFormat, "output", "o", "table", "Output format (table, json or yaml)")
	rootCmd.PersistentFlags().StringVar(&opts.WebhookURL, "slack-webhook-url", "", "Slack webhook URL to send notifications to")
	rootCmd.PersistentFlags().StringVar(&opts.Channel, "slack-channel", "", "Slack channel to send notifications to, requires --slack-auth-token to be set")
	rootCmd.PersistentFlags().StringVar(&opts.Token, "slack-auth-token", "", "Slack auth token to send notifications to, requires --slack-channel to be set")
	rootCmd.PersistentFlags().BoolVar(&opts.SlackAllowCustomWebhookHost, "slack-allow-custom-webhook-host", false, "Allow HTTPS Slack webhook URLs pointing to hosts outside hooks.slack.com and hooks.slack-gov.com")
	rootCmd.PersistentFlags().StringVar(&opts.ClusterName, "cluster-name", "", "Override the cluster name shown in CLI output and Slack notifications")
	rootCmd.PersistentFlags().BoolVar(&opts.DeleteFlag, "delete", false, "Delete unused resources")
	rootCmd.PersistentFlags().BoolVar(&opts.DryRun, "dry-run", false, "Preview resource deletions without mutating the cluster")
	rootCmd.PersistentFlags().BoolVar(&opts.NoInteractive, "no-interactive", false, "Do not prompt for confirmation when deleting resources. Be careful when using this flag!")
	rootCmd.PersistentFlags().BoolVarP(&opts.Verbose, "verbose", "v", false, "Verbose output (print empty namespaces)")
	rootCmd.PersistentFlags().BoolVarP(&opts.Quiet, "quiet", "q", false, "Suppress banner output in table mode")
	rootCmd.PersistentFlags().StringVar(&opts.GroupBy, "group-by", "namespace", "Group output by (namespace, resource)")
	rootCmd.PersistentFlags().BoolVar(&opts.ShowReason, "show-reason", false, "Print reason resource is considered unused")
	rootCmd.PersistentFlags().DurationVar(&scanTimeout, "timeout", 5*time.Minute, "Timeout for one-shot scans and individual exporter scrapes (not applied to interactive delete prompts)")
	rootCmd.PersistentFlags().IntVar(&opts.Concurrency, "concurrency", 0, "Maximum number of concurrent workers (0 selects automatic bounded default)")
	rootCmd.PersistentFlags().Float32Var(&kubeQPS, "kube-qps", korvus.DefaultKubeQPS, "Client-side Kubernetes API QPS limit")
	rootCmd.PersistentFlags().IntVar(&kubeBurst, "kube-burst", korvus.DefaultKubeBurst, "Client-side Kubernetes API burst limit")
}

func Execute() {
	ExecuteContext(context.Background())
}

func ExecuteContext(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}
	if err := rootCmd.ExecuteContext(parent); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func addFilterOptionsFlag(cmd *cobra.Command, opts *filters.Options) {
	cmd.PersistentFlags().StringSliceVarP(&opts.ExcludeLabels, "exclude-labels", "l", opts.ExcludeLabels, "Selector to filter out, Example: --exclude-labels key1=value1,key2=value2. If --include-labels is set, --exclude-labels will be ignored")
	cmd.PersistentFlags().StringVar(&opts.NewerThan, "newer-than", opts.NewerThan, "The maximum age of the resources to be considered unused. This flag cannot be used together with older-than flag. Example: --newer-than=1h2m")
	cmd.PersistentFlags().StringVar(&opts.OlderThan, "older-than", opts.OlderThan, "The minimum age of the resources to be considered unused. This flag cannot be used together with newer-than flag. Example: --older-than=1h2m")
	cmd.PersistentFlags().StringVar(&opts.IncludeLabels, "include-labels", opts.IncludeLabels, "Kubernetes label selector to include matching resources, Example: --include-labels 'app in (web,api)'")
	cmd.PersistentFlags().StringSliceVarP(&opts.ExcludeNamespaces, "exclude-namespaces", "e", opts.ExcludeNamespaces, "Namespaces to be excluded, split by commas. Example: --exclude-namespaces ns1,ns2,ns3. If --include-namespaces is set, --exclude-namespaces will be ignored")
	cmd.PersistentFlags().StringSliceVarP(&opts.IncludeNamespaces, "include-namespaces", "n", opts.IncludeNamespaces, "Namespaces to run on, split by commas. Example: --include-namespaces ns1,ns2,ns3. If set, non-namespaced resources will be ignored")
	cmd.PersistentFlags().BoolVar(&opts.IgnoreOwnerReferences, "ignore-owner-references", false, "Skip resources that have ownerReferences set (for all resource types)")
	cmd.PersistentFlags().BoolVar(&opts.SkipNamespaceValidation, "skip-namespace-validation", false, "Skip namespace existence validation (requires --include-namespaces). Use in permission-limited clusters with only Role/RoleBinding")
}

// shouldSkipKubeInitialization determines if a command should skip kubeconfig initialization.
func shouldSkipKubeInitialization(cmd *cobra.Command) bool {
	cmdName := cmd.Name()

	if cmdName == "version" || cmdName == "help" || cmdName == "completion" {
		return true
	}

	if cmd.Parent() != nil && cmd.Parent().Name() == "completion" {
		return true
	}

	shellCompletionCommands := []string{"bash", "zsh", "fish", "powershell"}
	for _, shellCmd := range shellCompletionCommands {
		if cmdName == shellCmd {
			return true
		}
	}

	return false
}
