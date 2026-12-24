package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"
)

// maxFolders limits how many folders one press of Tab lists.
const maxFolders = 40

// askFolder asks for a path on the terminal, where Tab completes it as in a shell.
func (p prompt) askFolder(ctx context.Context, question string) (path string, err error) {
	// Unlike the raw mode of the package term, this leaves Ctrl-C to the terminal, so it interrupts
	// mazu here as everywhere else.
	if err := setTerminal("-icanon", "min", "1", "-echo"); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, setTerminal("icanon", "echo")) }()

	terminal := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{p.in, p.out}, question)
	if width, height, err := term.GetSize(int(os.Stdin.Fd())); err == nil && width > 0 {
		if err := terminal.SetSize(width, height); err != nil {
			return "", err
		}
	}
	terminal.AutoCompleteCallback = func(line string, position int, key rune) (string, int, bool) {
		if key != '\t' || position != len(line) {
			return "", 0, false
		}
		completed, choices := completeFolder(line)
		if completed == line && len(choices) > 1 {
			fmt.Fprintln(terminal, listFolders(choices))
		}
		return completed, len(completed), true
	}
	path, err = p.wait(ctx, terminal.ReadLine)
	if err != nil {
		fmt.Fprintln(p.out)
	}
	return path, err
}

// completeFolder adds to typed what all folders that start with it have in common, and returns the
// names of these folders.
func completeFolder(typed string) (string, []string) {
	if !filepath.IsAbs(typed) {
		return typed, nil
	}
	parent, start := filepath.Split(typed)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return typed, nil // As in a shell, Tab does nothing where it finds nothing.
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		hidden := strings.HasPrefix(name, ".") && !strings.HasPrefix(start, ".")
		if hidden || !strings.HasPrefix(name, start) || !printable(name) {
			continue
		}
		// Unlike the entry, this follows links.
		if info, err := os.Stat(filepath.Join(parent, name)); err == nil && info.IsDir() {
			names = append(names, name)
		}
	}
	switch len(names) {
	case 0:
		return typed, nil
	case 1:
		return parent + names[0] + "/", names
	}
	common := names[0]
	for _, name := range names[1:] {
		for !strings.HasPrefix(name, common) {
			_, size := utf8.DecodeLastRuneInString(common)
			common = common[:len(common)-size]
		}
	}
	return parent + common, names
}

func listFolders(names []string) string {
	if len(names) <= maxFolders {
		return strings.Join(names, "  ")
	}
	return fmt.Sprintf("%s  and %d more",
		strings.Join(names[:maxFolders], "  "), len(names)-maxFolders)
}

// printable is false for names that could send commands to the terminal.
func printable(name string) bool {
	return utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}
