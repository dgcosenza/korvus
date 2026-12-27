package korvus

import (
	"github.com/spf13/cobra"

	"github.com/dgcosenza/korvus/pkg/utils"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print korvus version information",
	Args:  cobra.ExactArgs(0),
	Run: func(cmd *cobra.Command, args []string) {
		utils.PrintVersion("")
	},
}

func init() {
	rootCmd.AddCommand(versionCmd)
}
