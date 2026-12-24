package mcp

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

const (
	// maxOptions is what the question tools of assistants take. The user can type anything else.
	maxOptions = 4
	// askYourself is the same for every client: some hide the forms of a server, and the call hangs.
	askYourself = "Use your own question tool, such as AskUserQuestion; without one, write the " +
		"question as a short message, in a code block to keep its columns. Translate it if the user " +
		"speaks another language."
)

// question has the shape that AskUserQuestion takes, so that assistants pass it on as it is.
type question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header"`
	MultiSelect bool     `json:"multiSelect"`
	Options     []option `json:"options"`
}

type option struct {
	Label       string `json:"label"`
	Description string `json:"description"`
}

func yesOrNo(does string) []option {
	return []option{{"Yes", does}, {"No", "change nothing"}}
}

// row is one fact of a card. An empty one is left out.
type row struct{ name, value string }

// card shows what would happen, one fact on each line, and then asks. The heading has a line of its
// own, so that a title cannot pass for a part of the text around it.
func card(heading string, rows []row, ask string) string {
	var text strings.Builder
	if heading != "" {
		text.WriteString(strings.Join(strings.Fields(heading), " ") + "\n\n")
	}
	for _, r := range rows {
		if r.value != "" {
			fmt.Fprintf(&text, "%-10s %s\n", r.name, r.value)
		}
	}
	return text.String() + "\n" + ask
}

func heading(name servarr.Untrusted, year int) string {
	return titled(string(cmp.Or(name, "This title")), year)
}
