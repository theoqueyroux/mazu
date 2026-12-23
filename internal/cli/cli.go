// Package cli maps command line arguments to projpira's operations.
package cli

import (
	"errors"
	"fmt"
	"io"
)

const usage = `Usage: projpira <command>
`

var errUsage = errors.New("unknown or missing command")

// Run executes the command named by args and writes its output to stdout.
func Run(args []string, stdout io.Writer) error {
	if len(args) == 1 && args[0] == "help" {
		_, err := io.WriteString(stdout, usage)
		return err
	}
	return fmt.Errorf("%w\n%s", errUsage, usage)
}
