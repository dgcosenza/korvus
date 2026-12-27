package utils

import (
	"fmt"

	"github.com/fatih/color"
)

// Version is the Korvus release version and may be overridden at build time via -ldflags.
var Version = "1.0.0"

func PrintVersion(cluster string) {
	fmt.Printf("korvus version: v%s\n", Version)
	if cluster != "" {
		fmt.Printf("korvus cluster: %s\n", cluster)
	}
}

func PrintLogo(outputFormat string, cluster string, quiet ...bool) {
	if len(quiet) > 0 && quiet[0] {
		return
	}
	if outputFormat != "table" {
		return
	}

	boldBlue := color.New(color.FgHiBlue, color.Bold)
	asciiLogo := `
  _  _____  ______     ___   _ ____
 | |/ / _ \|  _ \ \   / / | | / ___|
 | ' / | | | |_) \ \ / /| | | \___ \
 | . \ |_| |  _ < \ V / | |_| |___) |
 |_|\_\___/|_| \_\ \_/   \___/|____/
`
	PrintVersion(cluster)
	_, _ = boldBlue.Println(asciiLogo)
}
