package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var pcCmd = &cobra.Command{
	Use:     "priorityclass",
	Aliases: []string{"pc", "priorityclasses"},
	Short:   "Gets unused priorityClasses",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedPriorityClasses(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(pcCmd)
}
