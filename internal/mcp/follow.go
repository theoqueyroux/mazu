package mcp

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/mazu/internal/servarr"
)

type followInput struct {
	ID      int    `json:"id" jsonschema:"id of a series from search"`
	Quality string `json:"quality,omitempty" jsonschema:"720p, 1080p or 4K, if they said it"`
	Stop    bool   `json:"stop,omitempty" jsonschema:"no longer follow it"`
}

type followOutput struct {
	State    downloadState     `json:"state"`
	Title    servarr.Untrusted `json:"untrusted_title,omitempty"`
	Year     int               `json:"year,omitempty"`
	Followed bool              `json:"followed"`
	Quality  string            `json:"quality,omitempty" jsonschema:"best one for new episodes"`
	Choices  []string          `json:"quality_choices,omitempty"`
	Airs     string            `json:"next_episode_airs,omitempty" jsonschema:"date of the server"`
	Next     string            `json:"next"`
}

// follow hands the series to Sonarr, which looks for new episodes whenever mazu wakes it. It only
// asks for the quality, of a series that has none yet.
func (s *server) follow(
	ctx context.Context, request *mcp.CallToolRequest, in followInput,
) (*mcp.CallToolResult, followOutput, error) {
	if answer, ok := request.Params.InputResponses[question].(*mcp.ElicitResult); ok {
		if answer.Action != "accept" {
			return nil, followOutput{
				State: declined, Next: "The user did not agree or did not answer. Nothing was changed.",
			}, nil
		}
		in.Quality = text(answer.Content["quality"])
	}
	resolution, ok := servarr.ParseResolution(in.Quality)
	if in.Quality != "" && !ok {
		return nil, followOutput{}, problem("quality can be 720p, 1080p or 4K")
	}
	s.starting.Add(1)
	defer s.starting.Done()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), startTimeout)
	defer cancel()
	done, err := s.wake(ctx, "sonarr")
	if err != nil {
		return nil, followOutput{}, err
	}
	defer done()
	if !in.Stop && !ok {
		_, err := s.Sonarr.FindSeries(ctx, in.ID)
		if errors.Is(err, servarr.ErrNoTitle) {
			result, out := s.askFollowQuality(request, in.ID)
			return result, out, nil
		}
		if err != nil {
			return nil, followOutput{}, failed("sonarr", "look for the series", err)
		}
	}
	out, err := s.changeFollowing(ctx, in, resolution)
	return nil, out, err
}

func (s *server) askFollowQuality(
	request *mcp.CallToolRequest, id int,
) (*mcp.CallToolResult, followOutput) {
	found, _ := s.matches.get(target{kind: series, id: id})
	all := qualityNames(servarr.DefaultResolution)
	if canAsk(request) {
		name := "this series"
		if found.Title != "" {
			name = fmt.Sprintf("%q", found.Title)
		}
		return ask("", "Which quality for new episodes of "+name+"?", object(map[string]any{
			"quality": field("Quality", all, all[0]),
		})), followOutput{}
	}
	return nil, followOutput{
		State: needsChoice, Title: found.Title, Year: found.Year, Choices: all,
		Next: "Nothing was changed. Ask the user for the quality of new episodes, with the first one " +
			"preselected. " + askYourself + " Then call follow again with it.",
	}
}

// changeFollowing keeps the quality that the series has if resolution is zero.
func (s *server) changeFollowing(
	ctx context.Context, in followInput, resolution int,
) (followOutput, error) {
	wanted := target{kind: series, id: in.ID}
	unlock, err := s.lock(ctx, "title", wanted)
	if err != nil {
		return followOutput{}, err
	}
	defer unlock()
	var show servarr.Series
	if in.Stop {
		show, err = s.stopFollowing(ctx, wanted)
	} else {
		show, err = s.startFollowing(ctx, wanted, resolution)
	}
	if err != nil {
		return followOutput{}, failed("sonarr", "change what it follows", err)
	}
	out := followOutput{State: changed, Title: show.Title, Year: show.Year, Followed: !in.Stop}
	// As it goes to sleep, the hold unit plans when Sonarr has to wake for the next episode.
	if err := keepUntilImported(ctx, "sonarr"); err != nil {
		return out, problem("the change is saved, but Sonarr may not wake by itself for new " +
			"episodes; " + checkServer)
	}
	if in.Stop {
		out.Next = "Tell the user that no new episodes will come. What is there stays."
		return out, nil
	}
	if kept, err := s.Sonarr.Resolution(ctx, show.ID); err == nil && kept > 0 {
		out.Quality = servarr.ResolutionName(kept)
	}
	if !show.NextAiring.IsZero() {
		out.Airs = show.NextAiring.Local().Format(time.DateOnly)
	}
	out.Next = "Tell the user when the next episode airs, if it is known, and that Sonarr picks " +
		"each one in the quality of this series, but does not choose the audio. Episodes that aired " +
		"before only come with download."
	return out, nil
}

func (s *server) startFollowing(
	ctx context.Context, wanted target, resolution int,
) (servarr.Series, error) {
	from := shows{s.Sonarr}
	if err := s.checkIndexers(ctx, from); err != nil {
		return servarr.Series{}, err
	}
	if err := s.claim(wanted); err != nil {
		return servarr.Series{}, err
	}
	show, opened, err := from.add(ctx, wanted)
	if errors.Is(err, servarr.ErrNoTitle) {
		err = problem("no series has this id; search gives the right one")
	}
	if err == nil && show.Ended {
		err = problem("this series has ended, so there is nothing to follow; download gets its seasons")
	}
	if err != nil {
		s.forget(ctx, from, proposal{wanted: wanted, title: opened})
		return show, err
	}
	if err := s.Sonarr.SetResolution(ctx, show.ID, resolution); err != nil {
		return show, err
	}
	if show.Followed() {
		return show, nil
	}
	if err := s.Sonarr.Follow(ctx, show.ID); err != nil {
		return show, err
	}
	return s.Sonarr.Series(ctx, show.ID)
}

func (s *server) stopFollowing(ctx context.Context, wanted target) (servarr.Series, error) {
	show, err := s.Sonarr.FindSeries(ctx, wanted.id)
	if errors.Is(err, servarr.ErrNoTitle) || err == nil && !show.Monitored {
		return show, problem("the user does not follow this series, so nothing was changed")
	}
	if err != nil {
		return show, err
	}
	return show, s.Sonarr.Unfollow(ctx, show.ID)
}
