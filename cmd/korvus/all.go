package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var allCmd = &cobra.Command{
	Use:   "all",
	Short: "Gets unused resources",
	Args:  cobra.ExactArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		korvus.SetNamespacedFlagState(cmd.Flags().Changed("namespaced"))

		response, err := korvus.GetUnusedAll(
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

func init() {
	allCmd.Flags().BoolVar(&opts.Namespaced, "namespaced", true, "If false, non-namespaced resources will be returned, otherwise returning namespaced resources by default. If not used, both are returned")
	rootCmd.AddCommand(allCmd)
}
