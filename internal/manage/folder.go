package manage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/theoqueyroux/mazu/internal/terminal"
)

// maxRows limits the list of folders that Tab shows.
const maxRows = 10

const clearBelow = "\x1b[J" // From the cursor to the end of the screen.

// askFolder asks for a path on the terminal, where Tab completes it as in a shell.
func (p prompt) askFolder(ctx context.Context, question string) (path string, err error) {
	// Unlike the raw mode of the package term, this leaves Ctrl-C to the terminal, so it interrupts
	// mazu here as everywhere else.
	done, err := terminal.Listen(terminal.Keys)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, done()) }()

	width, height, err := term.GetSize(int(os.Stdin.Fd()))
	if err != nil || width <= 0 || height <= 0 {
		width, height = 80, 24
	}
	keys := &folderKeys{prompt: p}
	editor := term.NewTerminal(keys, question)
	if err := editor.SetSize(width, height); err != nil {
		return "", err
	}
	editor.AutoCompleteCallback = func(line string, position int, key rune) (string, int, bool) {
		if key != '\t' || position != len(line) {
			return "", 0, false
		}
		completed, choices := completeFolder(line)
		if completed == line && len(choices) > 1 {
			keys.showBelow(folderRows(choices, width, max(1, min(maxRows, height/2))))
		}
		return completed, len(completed), true
	}
	path, err = p.wait(ctx, editor.ReadLine)
	if err != nil {
		fmt.Fprintln(p.out, clearBelow)
	}
	return path, err
}

// folderKeys passes on what the user types, and shows a list under it until the next key.
type folderKeys struct {
	prompt
	listed bool
}

// Read returns one byte at a time, so that the screen shows all earlier keys when Tab draws on it.
func (k *folderKeys) Read(buffer []byte) (int, error) {
	count, err := k.in.Read(buffer[:min(1, len(buffer))])
	if k.listed && count > 0 {
		k.listed = false
		fmt.Fprint(k.out, clearBelow)
	}
	return count, err
}

func (k *folderKeys) Write(text []byte) (int, error) { return k.out.Write(text) }

// showBelow draws rows under the cursor, which is at the end of the line, and puts it back.
func (k *folderKeys) showBelow(rows []string) {
	k.listed = true
	// On the last row of the window, moving down scrolls. Do that first, as the terminal saves a
	// place on the screen and not in the text. Without wrapping, no name takes a second row.
	fmt.Fprintf(k.out, "%s\x1b[%dA\x1b7\x1b[?7l\r\n%s\x1b[?7h\x1b8",
		strings.Repeat("\x1bD", len(rows)), len(rows), strings.Join(rows, "\r\n"))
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

// folderRows fills up to limit rows with names. If not all fit, the last one says how many are left
// out.
func folderRows(names []string, width, limit int) []string {
	rows, first := []string{names[0]}, 0 // first is the index of the first name in the last row.
	for i, name := range names[1:] {
		last := &rows[len(rows)-1]
		if longer := *last + "  " + name; utf8.RuneCountInString(longer) < width {
			*last = longer
			continue
		}
		if len(rows) == limit {
			*last = fmt.Sprintf("and %d more", len(names)-first)
			break
		}
		rows, first = append(rows, name), i+1
	}
	return rows
}

// printable is false for names that could send commands to the terminal.
func printable(name string) bool {
	return utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) })
}
