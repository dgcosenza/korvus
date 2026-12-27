package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var netpolCmd = &cobra.Command{
	Use:     "networkpolicy",
	Aliases: []string{"netpol", "networkpolicies"},
	Short:   "Gets unused networkpolicies",
	Args:    cobra.ExactArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedNetworkPolicies(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(netpolCmd)
}
