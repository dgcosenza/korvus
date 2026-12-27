package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/korvus"
)

var volumeAttachmentCmd = &cobra.Command{
	Use:     "volumeattachment",
	Aliases: []string{"va", "volumeattachments"},
	Short:   "Gets unused volumeattachments",
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		response, err := korvus.GetUnusedVolumeAttachments(filterOptions, kubeClients.Clientset, outputFormat, opts)
		if err != nil {
			return err
		}
		printCommandOutput(response)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(volumeAttachmentCmd)
}
