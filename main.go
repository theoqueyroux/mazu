// Command projpira installs and runs Jellyfin and its companion services as one thing.
package main

import (
	"fmt"
	"os"

	"github.com/theoqueyroux/projpira/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "projpira:", err)
		os.Exit(1)
	}
}
