// Command mazu installs and runs Jellyfin and its companion services as one thing.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/theoqueyroux/mazu/internal/cli"
	"github.com/theoqueyroux/mazu/internal/terminal"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(),
		os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	err := cli.Run(ctx, os.Args[1:], os.Stdout)
	interrupted := ctx.Err() != nil
	stop()
	if err != nil {
		if interrupted && !terminal.Hushed() {
			fmt.Fprintln(os.Stderr) // The terminal shows ^C on the last line.
		}
		fmt.Fprintln(os.Stderr, "mazu:", err)
		os.Exit(1)
	}
}
