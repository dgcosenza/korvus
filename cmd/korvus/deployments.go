package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var deploymentCmd = &cobra.Command{
	Use:     "deployment",
	Aliases: []string{"deploy", "deployments"},
	Short:   "Gets unused deployments",
	Args:    cobra.ExactArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedDeployments(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(deploymentCmd)
}
