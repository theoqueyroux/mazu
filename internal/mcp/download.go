package mcp

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/pira/internal/bazarr"
	"github.com/theoqueyroux/pira/internal/servarr"
)

// startTimeout covers a new search, for a release that the service forgot meanwhile.
const startTimeout = 5 * time.Minute

type downloadInput struct {
	titleInput
	Release string        `json:"release_id,omitempty" jsonschema:"only if the user chose one"`
	Confirm *confirmation `json:"confirm,omitempty" jsonschema:"only after the user chose"`
}

// confirmation names what the user agreed to. Only one from a proposal can match it.
type confirmation struct {
	Proposal string            `json:"proposal_id"`
	Title    servarr.Untrusted `json:"untrusted_title"`
	choice
}

type downloadState string

const (
	needsChoice       downloadState = "choice_required"
	needsConfirmation downloadState = "confirmation_required"
	declined          downloadState = "declined"
	started           downloadState = "started"
	changed           downloadState = "changed"
)

type downloadOutput struct {
	State    downloadState     `json:"state"`
	Title    servarr.Untrusted `json:"untrusted_title"`
	Year     int               `json:"year,omitempty"`
	Proposal string            `json:"proposal_id,omitempty"`
	Choices  *choices          `json:"choices,omitempty"`
	Releases []release         `json:"releases,omitempty" jsonschema:"what was started"`
	Next     string            `json:"next"`
	Problems []string          `json:"problems,omitempty"`
}

// proposal is a download that waits for the user's answer.
type proposal struct {
	id     string
	wanted target
	title  title
	offers []offer // Any of them may be downloaded; best first.
	usual  servarr.Preference
}

func (p proposal) output(state downloadState, next string) downloadOutput {
	return downloadOutput{State: state, Title: p.title.name, Year: p.title.year, Next: next}
}

func (s *server) download(
	ctx context.Context, request *mcp.CallToolRequest, in downloadInput,
) (*mcp.CallToolResult, downloadOutput, error) {
	wanted, err := in.target()
	if err != nil {
		return nil, downloadOutput{}, err
	}
	if canAsk(request) {
		return s.downloadAsking(ctx, request, wanted, in.Release)
	}
	if in.Confirm != nil {
		out, err := s.downloadConfirmed(ctx, wanted, *in.Confirm)
		return nil, out, err
	}
	proposed, err := s.propose(ctx, wanted, in.Release)
	if err != nil {
		return nil, downloadOutput{}, err
	}
	out := proposed.output(needsChoice, "Nothing was started. Let the user choose a quality, an "+
		"audio language and subtitles, if possible with a form of your own. The first of each is "+
		"the usual one. Only then call download again with the same arguments and confirm: this "+
		"proposal_id and untrusted_title, and the text of each choice, unchanged.")
	all := proposed.choices()
	out.Proposal, out.Choices = proposed.id, &all
	return nil, out, nil
}

func (s *server) downloadConfirmed(
	ctx context.Context, wanted target, confirm confirmation,
) (downloadOutput, error) {
	proposed, ok := s.proposals.get(confirm.Proposal)
	if !ok || proposed.wanted != wanted || proposed.title.name != confirm.Title {
		return downloadOutput{}, problem("confirm matches no proposal, so nothing was started; " +
			"call download without confirm and ask the user about what it proposes")
	}
	return s.start(ctx, proposed, confirm.choice)
}

// canAsk reports whether the client can put a question to the user. One that names no mode
// supports forms.
func canAsk(request *mcp.CallToolRequest) bool {
	capabilities := request.ClientCapabilities()
	if capabilities == nil || capabilities.Elicitation == nil {
		return false
	}
	return capabilities.Elicitation.Form != nil || capabilities.Elicitation.URL == nil
}

// downloadAsking runs twice: it answers the first call with a form for the user, and the
// client calls again with their answer.
func (s *server) downloadAsking(
	ctx context.Context, request *mcp.CallToolRequest, wanted target, releaseID string,
) (*mcp.CallToolResult, downloadOutput, error) {
	answer, ok := request.Params.InputResponses[question].(*mcp.ElicitResult)
	if !ok {
		proposed, err := s.propose(ctx, wanted, releaseID)
		if err != nil {
			return nil, downloadOutput{}, err
		}
		return ask(proposed.id, proposed.question(), proposed.choices().form()),
			downloadOutput{}, nil
	}
	proposed, ok := s.proposals.get(request.Params.RequestState)
	if !ok || proposed.wanted != wanted {
		return nil, downloadOutput{}, problem("the user's answer belongs to no proposal, so " +
			"nothing was started; call download again")
	}
	if answer.Action != "accept" {
		s.proposals.Delete(proposed.id)
		return nil, proposed.output(declined, "The user did not agree or did not answer. "+
			"Nothing was started."), nil
	}
	out, err := s.start(ctx, proposed, choice{
		Quality:   text(answer.Content["quality"]),
		Audio:     text(answer.Content["audio"]),
		Subtitles: text(answer.Content["subtitles"]),
	})
	return nil, out, err
}

func text(value any) string {
	answer, _ := value.(string)
	return answer
}

// form uses the plainest schema, since each client knows other ways to name the choices.
func (c choices) form() map[string]any {
	field := func(title string, values []string) map[string]any {
		return map[string]any{
			"type": "string", "title": title, "enum": values, "default": values[0],
		}
	}
	return map[string]any{"type": "object", "properties": map[string]any{
		"quality":   field("Quality", c.Quality),
		"audio":     field("Audio language", c.Audio),
		"subtitles": field("Subtitles", c.Subtitles),
	}}
}

// question quotes the title, so that it cannot pass for a part of the question.
func (p proposal) question() string {
	name := fmt.Sprintf("%q (%d)", p.title.name, p.title.year)
	if p.wanted.kind == series {
		name += fmt.Sprintf(", season %d", p.wanted.season)
	}
	return fmt.Sprintf("Download %s? Your limit is %d GB per film. The audio is a guess from the "+
		"names of the releases. Subtitles are looked for once the video is in the library, and may "+
		"not exist.", name, p.usual.MaxGigabytes)
}

// propose finds what can be downloaded and remembers it under a new ID. It starts nothing.
func (s *server) propose(
	ctx context.Context, wanted target, releaseID string,
) (proposal, error) {
	usual, err := s.Preference()
	if err != nil {
		return proposal{}, err
	}
	from := s.catalogs[wanted.kind]
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return proposal{}, err
	}
	defer done()
	found, ok := s.listings.get(wanted)
	if !ok || time.Since(found.at) > listingAge {
		if found, err = s.list(ctx, from, wanted); err != nil {
			return proposal{}, err
		}
	}
	taken, err := from.taken(ctx, found.title)
	if err != nil {
		return proposal{}, failed(from.service(), "check what the library has", err)
	}
	offers, err := choose(found.offers, releaseID, taken)
	if err != nil {
		return proposal{}, err
	}
	proposed := proposal{
		id: rand.Text(), wanted: wanted, title: found.title, offers: offers, usual: usual,
	}
	s.proposals.Store(proposed.id, proposed)
	return proposed, nil
}

// choose returns the release with the given ID, or without an ID all that Radarr or Sonarr
// would accept themselves.
func choose(offers []offer, releaseID string, taken map[int]string) ([]offer, error) {
	if releaseID == "" {
		return chooseAcceptable(offers, taken)
	}
	for _, o := range offers {
		if o.id() == releaseID {
			return []offer{o}, checkFree(o, taken)
		}
	}
	return nil, problem("no release has this release_id now; call options for the current ones")
}

func chooseAcceptable(offers []offer, taken map[int]string) ([]offer, error) {
	acceptable := slices.DeleteFunc(slices.Clone(offers), func(o offer) bool {
		return len(o.Rejections) > 0 || checkFree(o, taken) != nil
	})
	if len(acceptable) > 0 {
		return acceptable, nil
	}
	return nil, whyNone(offers, taken)
}

func whyNone(offers []offer, taken map[int]string) error {
	if len(offers) == 0 {
		return problem("no indexer offers this title now")
	}
	for _, o := range offers {
		if checkFree(o, taken) == nil {
			return problem("nothing fits the user's limits, so nothing was started; options says " +
				"why. Ask the user whether to pick one of those releases anyway, by its " +
				"release_id, or to change the limits with set_preference")
		}
	}
	return checkFree(offers[0], taken)
}

// checkFree refuses what is there already: an import would delete the video it replaces.
func checkFree(o offer, taken map[int]string) error {
	for _, number := range o.episodes {
		reason, ok := taken[number]
		if ok && number == 0 {
			return problem("this title " + reason + "; nothing was started")
		}
		if ok {
			return problem(fmt.Sprintf("episode %d %s; nothing was started", number, reason))
		}
	}
	return nil
}

// start downloads what the user chose. It finishes even if the client leaves, so that
// no download is left behind without a unit that keeps its service up.
func (s *server) start(
	ctx context.Context, agreed proposal, answer choice,
) (downloadOutput, error) {
	chosen, subtitles, err := agreed.pick(answer)
	if err != nil {
		return downloadOutput{}, err
	}
	s.starting.Add(1)
	defer s.starting.Done()
	if _, first := s.proposals.LoadAndDelete(agreed.id); !first {
		return downloadOutput{}, problem("this proposal was used already")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), startTimeout)
	defer cancel()
	from := s.catalogs[agreed.wanted.kind]
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return downloadOutput{}, err
	}
	defer done()
	s.grabbing.Lock()
	running, problems := grabAll(ctx, from, agreed.title, chosen)
	s.grabbing.Unlock()
	// Also after a failure: the download may have started in spite of it.
	if err := keepUntilImported(ctx, from.service()); err != nil {
		problems = append(problems, "the services may stop before the download is complete; "+
			"it goes on when they wake up")
	}
	if len(running) == 0 {
		return downloadOutput{}, problem(strings.Join(problems, "\n"))
	}
	if subtitles != nil {
		if err := s.wantSubtitles(ctx, from, agreed.title, *subtitles); err != nil {
			problems = append(problems, "the download runs, but the subtitle language was not "+
				"saved: "+err.Error())
		}
	}
	out := agreed.output(started, "Tell the user what was chosen, with its size and seeders. "+
		"Call status to follow the download.")
	out.Releases, out.Problems = describeAll(running, agreed.usual.MaxBytes()), problems
	return out, nil
}

// wantSubtitles marks the title with a tag that Bazarr follows once it is in the library.
func (s *server) wantSubtitles(
	ctx context.Context, from catalog, wanted title, language bazarr.Language,
) error {
	done, err := s.wake(ctx, "bazarr")
	if err != nil {
		return err
	}
	defer done()
	if err := s.Bazarr.Offer(ctx, language); err != nil {
		return failed("bazarr", "prepare the language", err)
	}
	if err := from.SetTag(ctx, wanted.id, bazarr.TagPrefix, language.Tag()); err != nil {
		return failed(from.service(), "mark the title", err)
	}
	return nil
}

func grabAll(
	ctx context.Context, from catalog, wanted title, chosen []offer,
) ([]offer, []string) {
	taken, err := from.taken(ctx, wanted)
	if err != nil {
		return nil, []string{failed(from.service(), "check what the library has", err).Error()}
	}
	var running []offer
	var problems []string
	for _, o := range chosen {
		err := checkFree(o, taken)
		if err == nil {
			err = from.grab(ctx, wanted, o)
		}
		if err != nil {
			problems = append(problems, failed(from.service(), "start the download", err).Error())
			continue
		}
		running = append(running, o)
	}
	return running, problems
}
