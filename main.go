package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/dgcosenza/korvus/cmd/korvus"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	korvus.ExecuteContext(ctx)
}
