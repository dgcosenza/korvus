package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var pvCmd = &cobra.Command{
	Use:     "persistentvolume",
	Aliases: []string{"pv", "persistentvolumes"},
	Short:   "Gets unused pvs",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedPvs(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(pvCmd)
}
