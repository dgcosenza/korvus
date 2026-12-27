package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var rsCmd = &cobra.Command{
	Use:     "replicaset",
	Aliases: []string{"rs", "replicasets"},
	Short:   "Gets unused replicaSets",
	Args:    cobra.ExactArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedReplicaSets(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(rsCmd)
}
