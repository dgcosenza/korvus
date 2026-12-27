package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var crdCmd = &cobra.Command{
	Use:     "customresourcedefinition",
	Aliases: []string{"crd", "crds", "customresourcedefinitions"},
	Short:   "Gets unused crds",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedCrds(filterOptions, kubeClients.APIExtClient, kubeClients.DynamicClient, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(crdCmd)
}
