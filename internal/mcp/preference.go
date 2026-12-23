package mcp

import (
	"context"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/pira/internal/servarr"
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
	if in.Quality != "" {
		wanted.Resolution, _ = servarr.ParseResolution(in.Quality) // Check refuses zero.
	}
	if in.MaxGigabytes != 0 {
		wanted.MaxGigabytes = in.MaxGigabytes
	}
	if err := wanted.Check(); err != nil {
		return nil, changeOutput{}, problem(err.Error())
	}
	text := fmt.Sprintf("Let Radarr and Sonarr pick %s, for new titles?", wanted)
	if in.Library {
		text = fmt.Sprintf("Let Radarr and Sonarr pick %s, for new titles and all those in the "+
			"library?", wanted)
	}
	if result, out, err := s.agree(request, text, in.Confirm); err != nil {
		return result, out, unsettled(err)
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
