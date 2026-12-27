package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var roleBindingCmd = &cobra.Command{
	Use:     "rolebinding",
	Aliases: []string{"rb", "rolebindings"},
	Short:   "Gets unused role bindings",
	Args:    cobra.ExactArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedRoleBindings(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(roleBindingCmd)
}
