package mcp

import (
	"context"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const maxTitles = 20

type titlesInput struct {
	Titles []titleInput `json:"titles" jsonschema:"what the user may mean, likeliest first"`
}

type titlesOutput struct {
	State   downloadState `json:"state"`
	Chosen  *titleInput   `json:"chosen,omitempty"`
	Choices []string      `json:"untrusted_choices,omitempty" jsonschema:"in the order of titles"`
	Next    string        `json:"next"`
}

// chooseTitle lets the user say which of several matches, or which season, they mean.
func (s *server) chooseTitle(
	_ context.Context, request *mcp.CallToolRequest, in titlesInput,
) (*mcp.CallToolResult, titlesOutput, error) {
	labels, err := s.labels(in.Titles)
	if err != nil {
		return nil, titlesOutput{}, err
	}
	if !canAsk(request) {
		return nil, titlesOutput{
			State: needsChoice, Choices: labels,
			Next: "Ask the user which one they mean. " + askYourself + " Then call download.",
		}, nil
	}
	answer, ok := request.Params.InputResponses[question].(*mcp.ElicitResult)
	if !ok {
		return ask("title", "Which one do you mean?", object(map[string]any{
			"title": field("Title", labels, labels[0]),
		})), titlesOutput{}, nil
	}
	index := slices.Index(labels, text(answer.Content["title"]))
	if answer.Action != "accept" || index < 0 {
		return nil, titlesOutput{State: declined, Next: "The user chose none of them."}, nil
	}
	return nil, titlesOutput{
		State: chosen, Chosen: &in.Titles[index], Next: "Call download with what was chosen.",
	}, nil
}

// labels only names what search found, so that a form shows no text of the client's own.
func (s *server) labels(titles []titleInput) ([]string, error) {
	if len(titles) < 2 || len(titles) > maxTitles {
		return nil, problem(fmt.Sprintf("give 2 to %d titles; with one, call download", maxTitles))
	}
	var labels []string
	for _, t := range titles {
		found, ok := s.matches.get(target{kind: t.Kind, id: t.ID})
		if !ok {
			return nil, problem("search did not find one of these; call search first")
		}
		label := fmt.Sprintf("%s (%d), %s", found.Title, found.Year, t.Kind)
		if t.Season != nil {
			label += fmt.Sprintf(", season %d", *t.Season)
		}
		if slices.Contains(labels, label) {
			label += fmt.Sprintf(" [%d]", t.ID)
		}
		labels = append(labels, label)
	}
	return labels, nil
}
