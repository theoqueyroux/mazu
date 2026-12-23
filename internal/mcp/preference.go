package mcp

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

type preferenceOutput struct {
	Quality      string `json:"quality" jsonschema:"best one that is picked"`
	MaxGigabytes int    `json:"max_gigabytes" jsonschema:"for a film; episodes by their length"`
}

type preferenceInput struct {
	Quality      string   `json:"quality,omitempty" jsonschema:"720p, 1080p or 4K; omit to keep"`
	MaxGigabytes int      `json:"max_gigabytes,omitempty" jsonschema:"for a film; omit to keep"`
	Library      bool     `json:"apply_to_library,omitempty" jsonschema:"also for titles there now"`
	Confirm      *consent `json:"confirm,omitempty" jsonschema:"only after the user agreed"`
}

func (s *server) preference(context.Context, struct{}) (preferenceOutput, error) {
	current, err := s.Preference()
	return preferenceOutput{current.Quality(), current.MaxGigabytes}, err
}

func (s *server) setPreference(
	ctx context.Context, request *mcp.CallToolRequest, in preferenceInput,
) (*mcp.CallToolResult, changeOutput, error) {
	wanted, err := s.Preference()
	if err != nil {
		return nil, changeOutput{}, err
	}
	current := wanted
	if err := in.apply(&wanted); err != nil {
		return nil, changeOutput{}, err
	}
	text, fields := in.question(current, wanted), map[string]any{}
	if canAsk(request) {
		text, fields = openQuestion(current), in.form(wanted)
	}
	if result, out, err := s.agree(request, text, fields, in.Confirm); err != nil {
		return result, out, unsettled(err)
	}
	if canAsk(request) {
		in = answered(request, in)
	}
	if err := in.apply(&wanted); err != nil {
		return nil, changeOutput{}, err
	}
	if in.Confirm != nil && !in.changes() {
		return nil, changeOutput{}, problem("give what the user chose; nothing was changed")
	}
	done, err := s.wakeEach(ctx, "radarr", "sonarr")
	if err != nil {
		return nil, changeOutput{}, err
	}
	defer done()
	if err := s.SetPreference(ctx, wanted, in.Library); err != nil {
		return nil, changeOutput{}, failed("Radarr or Sonarr", "take the preference", err)
	}
	return nil, changeOutput{
		State: changed, Result: fmt.Sprintf("Radarr and Sonarr now pick %s.", wanted),
	}, nil
}

func (in preferenceInput) apply(wanted *servarr.Preference) error {
	if in.Quality != "" {
		wanted.Resolution, _ = servarr.ParseResolution(in.Quality) // Check refuses zero.
	}
	if in.MaxGigabytes != 0 {
		wanted.MaxGigabytes = in.MaxGigabytes
	}
	if err := wanted.Check(); err != nil {
		return problem(err.Error())
	}
	return nil
}

func (in preferenceInput) changes() bool {
	return in.Quality != "" || in.MaxGigabytes != 0 || in.Library
}

func openQuestion(current servarr.Preference) string {
	return fmt.Sprintf("What may Radarr and Sonarr pick by themselves? Now it is %s.", current)
}

// question asks for a yes to what the client gave, or for the values if it gave none.
func (in preferenceInput) question(current, wanted servarr.Preference) string {
	open := in.Confirm != nil && in.Confirm.Question == openQuestion(current)
	if open || !in.changes() {
		return openQuestion(current)
	}
	titles := "new titles"
	if in.Library {
		titles += " and all those in the library"
	}
	return fmt.Sprintf("Let Radarr and Sonarr pick %s, for %s?", wanted, titles)
}

func (in preferenceInput) form(wanted servarr.Preference) map[string]any {
	return map[string]any{
		"quality": field("Best quality", []string{"720p", "1080p", "4K"}, wanted.Quality()),
		"size": map[string]any{
			"type": "integer", "title": "Largest film in GB",
			"default": wanted.MaxGigabytes,
		},
		"library": map[string]any{
			"type": "boolean", "title": "Also for titles in the library", "default": in.Library,
		},
	}
}

// answered keeps what the client gave for a field that the user left out.
func answered(request *mcp.CallToolRequest, in preferenceInput) preferenceInput {
	answer := request.Params.InputResponses[question].(*mcp.ElicitResult).Content
	if quality := text(answer["quality"]); quality != "" {
		in.Quality = quality
	}
	if size, ok := answer["size"].(float64); ok {
		in.MaxGigabytes = int(size)
	}
	if library, ok := answer["library"].(bool); ok {
		in.Library = library
	}
	return in
}
