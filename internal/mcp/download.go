package mcp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/pira/internal/servarr"
)

// startTimeout covers a new search, for a release that the service forgot meanwhile.
const startTimeout = 5 * time.Minute

type downloadInput struct {
	titleInput
	Release string        `json:"release_id,omitempty" jsonschema:"from options; omit for the best"`
	Confirm *confirmation `json:"confirm,omitempty" jsonschema:"only after the user agreed"`
}

// confirmation names exactly what gets downloaded. Only a proposal's own can match it.
type confirmation struct {
	Proposal  string              `json:"proposal_id"`
	Title     servarr.Untrusted   `json:"untrusted_title"`
	Releases  []servarr.Untrusted `json:"untrusted_releases"`
	SizeBytes int64               `json:"size_bytes" jsonschema:"of all releases together"`
}

func (c confirmation) equal(other confirmation) bool {
	return c.Proposal == other.Proposal && c.Title == other.Title &&
		slices.Equal(c.Releases, other.Releases) && c.SizeBytes == other.SizeBytes
}

type downloadState string

const (
	needsConfirmation downloadState = "confirmation_required"
	declined          downloadState = "declined"
	started           downloadState = "started"
)

type downloadOutput struct {
	State    downloadState     `json:"state"`
	Title    servarr.Untrusted `json:"untrusted_title"`
	Year     int               `json:"year,omitempty"`
	Releases []release         `json:"releases" jsonschema:"what is proposed or was started"`
	Confirm  *confirmation     `json:"confirm,omitempty"`
	Next     string            `json:"next"`
	Problems []string          `json:"problems,omitempty"`
}

// proposal is a download that waits for the user's answer.
type proposal struct {
	wanted  target
	title   title
	offers  []offer
	confirm confirmation
}

func (p proposal) output(state downloadState, next string) downloadOutput {
	return downloadOutput{
		State: state, Title: p.title.name, Year: p.title.year,
		Releases: describeAll(p.offers), Next: next,
	}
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
	out := proposed.output(needsConfirmation, "Nothing was started. Show the user the title, "+
		"each release and its size. Only if they agree, call download again with the same "+
		"arguments and this confirm object, unchanged.")
	out.Confirm = &proposed.confirm
	return nil, out, nil
}

func (s *server) downloadConfirmed(
	ctx context.Context, wanted target, confirm confirmation,
) (downloadOutput, error) {
	proposed, ok := s.proposals.get(confirm.Proposal)
	if !ok || proposed.wanted != wanted || !proposed.confirm.equal(confirm) {
		return downloadOutput{}, problem("confirm matches no proposal, so nothing was started; " +
			"call download without confirm and ask the user about what it proposes")
	}
	return s.start(ctx, proposed)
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

const question = "download"

// downloadAsking runs twice: it answers the first call with a question to the user, and the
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
		return ask(proposed), downloadOutput{}, nil
	}
	proposed, ok := s.proposals.get(request.Params.RequestState)
	if !ok || proposed.wanted != wanted {
		return nil, downloadOutput{}, problem("the user's answer belongs to no proposal, so " +
			"nothing was started; call download again")
	}
	if answer.Action != "accept" {
		s.proposals.Delete(proposed.confirm.Proposal)
		return nil, proposed.output(declined, "The user did not agree. Nothing was started."), nil
	}
	out, err := s.start(ctx, proposed)
	return nil, out, err
}

func ask(proposed proposal) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		InputRequests: mcp.InputRequestMap{question: &mcp.ElicitParams{
			Mode:            "form",
			Message:         proposed.question(),
			RequestedSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		}},
		RequestState: proposed.confirm.Proposal,
	}
}

// question quotes the names, so that none can pass for a part of the question.
func (p proposal) question() string {
	var text strings.Builder
	fmt.Fprintf(&text, "Download %q (%d)", p.title.name, p.title.year)
	if p.wanted.kind == series {
		fmt.Fprintf(&text, ", season %d", p.wanted.season)
	}
	fmt.Fprintf(&text, ", %s in total?\n", formatSize(p.confirm.SizeBytes))
	for _, o := range p.offers {
		fmt.Fprintf(&text, "\nRelease %q: %s, %s, %d seeders",
			o.Title, o.Quality, formatSize(o.Size), o.Seeders)
	}
	return text.String()
}

// propose chooses what to download and remembers it under a new ID. It starts nothing.
func (s *server) propose(
	ctx context.Context, wanted target, releaseID string,
) (proposal, error) {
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
	proposed := proposal{wanted: wanted, title: found.title, offers: offers}
	proposed.confirm = confirmation{Proposal: rand.Text(), Title: found.title.name}
	for _, o := range offers {
		proposed.confirm.Releases = append(proposed.confirm.Releases, o.Title)
		proposed.confirm.SizeBytes += o.Size
	}
	s.proposals.Store(proposed.confirm.Proposal, proposed)
	return proposed, nil
}

// choose returns the release with the given ID, or the best ones without an ID.
func choose(offers []offer, releaseID string, taken map[int]string) ([]offer, error) {
	if releaseID == "" {
		return chooseBest(offers, taken)
	}
	for _, o := range offers {
		if o.id() == releaseID {
			return []offer{o}, checkFree(o, taken)
		}
	}
	return nil, problem("no release has this release_id now; call options for the current ones")
}

// chooseBest takes the first acceptable release of each episode, as Radarr and Sonarr do.
func chooseBest(offers []offer, taken map[int]string) ([]offer, error) {
	var chosen []offer
	covered := map[int]bool{}
	for _, o := range offers {
		overlaps := slices.ContainsFunc(o.episodes, func(number int) bool {
			return covered[number]
		})
		if len(o.Rejections) > 0 || overlaps || checkFree(o, taken) != nil {
			continue
		}
		chosen = append(chosen, o)
		for _, number := range o.episodes {
			covered[number] = true
		}
	}
	if len(chosen) > 0 {
		return chosen, nil
	}
	return nil, whyNone(offers, taken)
}

func whyNone(offers []offer, taken map[int]string) error {
	if len(offers) == 0 {
		return problem("no indexer offers this title now")
	}
	for _, o := range offers {
		if checkFree(o, taken) == nil {
			return problem("no release is good enough to pick by itself; call options, show " +
				"the user what there is and pass the release_id that they choose")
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

// start downloads what the user agreed to. It finishes even if the client leaves, so that
// no download is left behind without a unit that keeps its service up.
func (s *server) start(ctx context.Context, agreed proposal) (downloadOutput, error) {
	s.starting.Add(1)
	defer s.starting.Done()
	if _, first := s.proposals.LoadAndDelete(agreed.confirm.Proposal); !first {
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
	running, problems := grabAll(ctx, from, agreed)
	s.grabbing.Unlock()
	// Also after a failure: the download may have started in spite of it.
	if err := keepUntilImported(ctx, from.service()); err != nil {
		problems = append(problems, "the services may stop before the download is complete; "+
			"it goes on when they wake up")
	}
	if len(running) == 0 {
		return downloadOutput{}, problem(strings.Join(problems, "\n"))
	}
	agreed.offers = running
	out := agreed.output(started, "Call status to follow the download.")
	out.Problems = problems
	return out, nil
}

func grabAll(ctx context.Context, from catalog, agreed proposal) ([]offer, []string) {
	taken, err := from.taken(ctx, agreed.title)
	if err != nil {
		return nil, []string{failed(from.service(), "check what the library has", err).Error()}
	}
	var running []offer
	var problems []string
	for _, o := range agreed.offers {
		err := checkFree(o, taken)
		if err == nil {
			err = from.grab(ctx, agreed.title, o)
		}
		if err != nil {
			problems = append(problems, failed(from.service(), "start the download", err).Error())
			continue
		}
		running = append(running, o)
	}
	return running, problems
}
