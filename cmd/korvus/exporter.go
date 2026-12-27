package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var resourceList []string

var exporterCmd = &cobra.Command{
	Use:   "exporter",
	Short: "Start Prometheus metrics exporter",
	Args:  cobra.ExactArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		korvus.SetNamespacedFlagState(cmd.Flags().Changed("namespaced"))
		return korvus.Exporter(
			filterOptions,
			kubeClients.Clientset,
			kubeClients.APIExtClient,
			kubeClients.DynamicClient,
			"json",
			opts,
			resourceList,
		)
	},
}

func init() {
	exporterCmd.Flags().StringSliceVarP(&resourceList, "resources", "r", nil, "Comma-separated list of resources to monitor (e.g., deployment,service)")
	exporterCmd.Flags().BoolVar(&opts.Namespaced, "namespaced", true, "If false, non-namespaced resources will be returned, otherwise returning namespaced resources by default. If not used, both are returned")
	exporterCmd.Flags().StringVar(&opts.ExporterAddr, "exporter-addr", "", "Address for the Prometheus exporter HTTP server (default :8080, env EXPORTER_ADDR)")
	exporterCmd.Flags().StringVar(&opts.ExporterMetricsPath, "exporter-metrics-path", "/metrics", "HTTP path where Prometheus metrics are served")
	exporterCmd.Flags().StringVar(&opts.ExporterInterval, "exporter-interval", "", "Scrape interval duration >= 1m (e.g. 10m) or legacy integer minutes (env KORVUS_EXPORTER_INTERVAL / EXPORTER_INTERVAL)")
	rootCmd.AddCommand(exporterCmd)
}
