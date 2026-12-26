// Package style lays out what people read in a terminal.
package style

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"golang.org/x/term"
)

const (
	startDim = "\x1b[2m"
	endDim   = "\x1b[0m"
)

// dims is off as soon as one of the two outputs goes elsewhere, such as to a pipe or an assistant.
var dims = os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" &&
	term.IsTerminal(int(os.Stdout.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))

// Dim is for headings, labels and the keys of a list.
func Dim(text string) string {
	if !dims || strings.TrimSpace(text) == "" {
		return text
	}
	return startDim + text + endDim
}

// Label is what stands before a fact, as wide as every other one.
func Label(text string) string { return Dim(fmt.Sprintf("%-12s", text)) }

// Fact is a line with a label.
func Fact(label, value string) string { return Label(label) + value + "\n" }

// Table aligns the cells of each row below the heading.
func Table(heading []string, rows [][]string) string {
	var text strings.Builder
	lines := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	fmt.Fprintln(lines, strings.Join(heading, "\t"))
	for _, row := range rows {
		fmt.Fprintln(lines, strings.Join(row, "\t"))
	}
	lines.Flush() // A Builder takes everything.
	first, others, _ := strings.Cut(text.String(), "\n")
	return Dim(first) + "\n" + others
}

// Width is how many columns line takes.
func Width(line string) int {
	return utf8.RuneCountInString(strings.NewReplacer(startDim, "", endDim, "").Replace(line))
}
