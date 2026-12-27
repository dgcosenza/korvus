package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var clusterRoleBindingCmd = &cobra.Command{
	Use:     "clusterrolebinding",
	Aliases: []string{"crb", "clusterrolebindings"},
	Short:   "Gets unused cluster role bindings",
	Args:    cobra.ExactArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedClusterRoleBindings(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(clusterRoleBindingCmd)
}
