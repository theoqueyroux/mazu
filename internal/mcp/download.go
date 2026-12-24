package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
)

// startTimeout covers a new search, for a release that the service forgot meanwhile.
const startTimeout = 5 * time.Minute

const forgetTimeout = 30 * time.Second

type downloadInput struct {
	Kind  kind   `json:"kind"`
	ID    int    `json:"id,omitempty" jsonschema:"id from search, if you have it"`
	Title string `json:"title,omitempty" jsonschema:"without an id: the original or English title"`
	Year  int    `json:"year,omitempty" jsonschema:"of the title, if known; tells namesakes apart"`

	Season      *int  `json:"season,omitempty" jsonschema:"if they said it"`
	Episodes    []int `json:"episodes,omitempty" jsonschema:"their numbers; omit for whole seasons"`
	MoreSeasons []int `json:"more_seasons,omitempty" jsonschema:"others of the same request"`

	Quality   string        `json:"quality,omitempty" jsonschema:"720p, 1080p or 4K, if they said it"`
	Audio     string        `json:"audio,omitempty" jsonschema:"English name of a language, or Any"`
	Subtitles string        `json:"subtitles,omitempty" jsonschema:"the same, or As set in Bazarr"`
	Confirm   *confirmation `json:"confirm,omitempty" jsonschema:"only after the user chose"`
}

// confirmation names what the user agreed to. Only one from a proposal can match it.
type confirmation struct {
	Proposal string            `json:"proposal_id"`
	Title    servarr.Untrusted `json:"untrusted_title"`
	Season   *int              `json:"season,omitempty" jsonschema:"if there were seasons to choose"`
	choice
}

type downloadState string

const (
	needsChoice       downloadState = "choice_required"
	needsConfirmation downloadState = "confirmation_required"
	declined          downloadState = "declined"
	chosen            downloadState = "chosen"
	started           downloadState = "started"
	changed           downloadState = "changed"
)

type downloadOutput struct {
	State    downloadState     `json:"state"`
	Title    servarr.Untrusted `json:"untrusted_title"`
	Year     int               `json:"year,omitempty"`
	Proposal string            `json:"proposal_id,omitempty"`
	Reasons  []string          `json:"untrusted_reasons,omitempty" jsonschema:"against them all"`
	Season   *int              `json:"season,omitempty"`
	Episodes []int             `json:"episodes,omitempty"`
	More     []int             `json:"more_seasons,omitempty"`
	Choices  *choices          `json:"choices,omitempty"`
	Releases []release         `json:"releases,omitempty" jsonschema:"what was started"`
	Next     string            `json:"next"`
	Problems []string          `json:"problems,omitempty"`
}

// proposal is a download that waits for the user's answer.
type proposal struct {
	id     string
	asked  string // The request, in the words of the client.
	wanted target
	more   []int // Other seasons that the answer is for too.
	title  title
	offers []offer        // Any of them may be downloaded; best first.
	said   servarr.Choice // By the user, with the request.
	first  servarr.Choice // To offer first: said, or taken last; the title has its quality.
	beyond bool           // The offers are outside the limits, because nothing is within them.
}

func (p proposal) output(state downloadState, next string) downloadOutput {
	out := downloadOutput{State: state, Title: p.title.name, Year: p.title.year, Next: next}
	if p.wanted.kind == series {
		out.Season, out.Episodes, out.More = &p.wanted.season, p.title.episodes, p.more
	}
	return out
}

func (s *server) download(
	ctx context.Context, request *mcp.CallToolRequest, in downloadInput,
) (*mcp.CallToolResult, downloadOutput, error) {
	said, err := in.said()
	if err != nil {
		return nil, downloadOutput{}, err
	}
	answer, answered := request.Params.InputResponses[question].(*mcp.ElicitResult)
	id := request.Params.RequestState
	if in.Confirm != nil {
		id = in.Confirm.Proposal
	}
	if pick, ok := s.picks.get(id); ok && (in.Confirm != nil || answered) {
		return s.picked(ctx, request, in, pick, answer)
	}
	if in.Confirm != nil {
		out, err := s.downloadConfirmed(ctx, in.String(), *in.Confirm)
		return nil, out, err
	}
	if answered {
		out, err := s.downloadAnswered(ctx, id, in.String(), answer)
		return nil, out, err
	}
	pick, err := s.candidates(ctx, in, said)
	if err != nil {
		return nil, downloadOutput{}, err
	}
	if len(pick.titles) > 1 || len(pick.seasons) > 1 {
		return s.askWhich(request, pick)
	}
	wanted, err := pick.target(pick.labels()[0], nil)
	if err != nil {
		return nil, downloadOutput{}, err
	}
	// The user agreed to this season together with an earlier one.
	took, ok := s.agreed.get(wanted)
	for _, season := range pick.more {
		other := wanted
		other.season = season
		_, known := s.agreed.get(other)
		ok = ok && known
	}
	// They may have changed their mind since.
	changed := said.Resolution != 0 && said.Resolution != took.Resolution ||
		said.Audio != "" && said.Audio != took.Audio ||
		said.Subtitles != "" && said.Subtitles != took.Subtitles
	if ok && !changed {
		return s.downloadChosen(ctx, request, in, wanted, took, true)
	}
	return s.downloadChosen(ctx, request, in, wanted, said, false)
}

// downloadChosen asks about the title, or starts it if the user agreed to all of it and it is
// there as they want it.
func (s *server) downloadChosen(
	ctx context.Context, request *mcp.CallToolRequest, in downloadInput, wanted target,
	said servarr.Choice, agreed bool,
) (*mcp.CallToolResult, downloadOutput, error) {
	s.warmSubtitles(ctx, said)
	proposed, err := s.propose(ctx, in, wanted, said)
	if err != nil {
		return nil, downloadOutput{}, err
	}
	if agreed && !proposed.beyond && !proposed.missing() {
		out, err := s.start(ctx, proposed, choice{})
		return nil, out, err
	}
	all := proposed.choices()
	if canAsk(request) {
		return ask(proposed.id, proposed.question(), all.form()), downloadOutput{}, nil
	}
	next := askInOneGo
	if proposed.beyond {
		next = "Every release has a drawback; tell the user so, with the reasons. " + next
	}
	if proposed.missing() {
		next = "Not everything that the user asked for is available; tell them so. " + next
	}
	out := proposed.output(needsChoice, next)
	out.Proposal, out.Choices, out.Reasons = proposed.id, &all, proposed.reasons()
	return nil, out, nil
}

const noAnswer = "The user did not agree or did not answer. Nothing was started."

const askInOneGo = "Nothing was started. Ask the user to confirm the title, with its year and " +
	"season, and to pick from each of the choices. The first ones are what they said or usually " +
	"take, so preselect them and add nothing else. " + askYourself + " Then call download again " +
	"with the same arguments and confirm: this proposal_id, the untrusted_title and what they " +
	"picked, as it is written there. Of a quality, the part before the comma or colon is enough."

// warmSubtitles wakes Bazarr while the user reads the form, if they will probably choose subtitles.
// start waits for it, and tells if it fails.
func (s *server) warmSubtitles(ctx context.Context, said servarr.Choice) {
	last, _ := s.LastChoice()
	if wanted := cmp.Or(said.Subtitles, last.Subtitles, usualSubtitles); wanted == usualSubtitles {
		return
	}
	go func() {
		if done, err := s.wake(context.WithoutCancel(ctx), "bazarr"); err == nil {
			done()
		}
	}()
}

func (s *server) downloadConfirmed(
	ctx context.Context, asked string, confirm confirmation,
) (downloadOutput, error) {
	proposed, ok := s.proposals.get(confirm.Proposal)
	if !ok || proposed.asked != asked || proposed.title.name != confirm.Title {
		return downloadOutput{}, problem("confirm matches no proposal, so nothing was started; " +
			"call download without confirm and ask the user about what it proposes")
	}
	return s.start(ctx, proposed, confirm.choice)
}

// hidesForms reports whether this is Claude Code without a terminal, such as under Remote Control.
// It says that it can show forms, but nobody sees them and the call hangs.
func hidesForms() bool {
	entry := os.Getenv("CLAUDE_CODE_ENTRYPOINT")
	return strings.HasPrefix(entry, "sdk-") || entry == "remote-control" ||
		os.Getenv("CLAUDE_CODE_ENVIRONMENT_KIND") == "bridge"
}

// canAsk reports whether the client can put a question to the user. One that names no mode
// supports forms.
func canAsk(request *mcp.CallToolRequest) bool {
	if hidesForms() {
		return false
	}
	capabilities := request.ClientCapabilities()
	if capabilities == nil || capabilities.Elicitation == nil {
		return false
	}
	return capabilities.Elicitation.Form != nil || capabilities.Elicitation.URL == nil
}

// downloadAnswered takes the form that the first call showed, as the client calls again with it.
func (s *server) downloadAnswered(
	ctx context.Context, id, asked string, answer *mcp.ElicitResult,
) (downloadOutput, error) {
	proposed, ok := s.proposals.get(id)
	if !ok || proposed.asked != asked {
		return downloadOutput{}, problem("the user's answer belongs to no proposal, so " +
			"nothing was started; call download again")
	}
	if answer.Action != "accept" {
		s.withdraw(ctx, proposed)
		return proposed.output(declined, noAnswer), nil
	}
	return s.start(ctx, proposed, choice{
		Quality:   text(answer.Content["quality"]),
		Audio:     text(answer.Content["audio"]),
		Subtitles: text(answer.Content["subtitles"]),
	})
}

// name quotes the title, so that it cannot pass for a part of the text around it.
func (p proposal) name() string {
	name := titled(fmt.Sprintf("%q", p.title.name), p.title.year)
	if p.wanted.kind == series {
		name += ", " + part(p.wanted.season, p.title.episodes)
	}
	return name
}

func (p proposal) question() string {
	name := "Download " + p.name()
	if len(p.more) > 0 {
		name += " and also " + seasonList(p.more)
	}
	name += "?"
	if p.beyond {
		name += fmt.Sprintf(" Every release has a drawback: %q.", p.reasons())
	}
	if p.missing() {
		name += " Not everything that you asked for is available."
	}
	return name
}

// propose finds what can be downloaded and remembers it under a new ID. It starts nothing.
func (s *server) propose(
	ctx context.Context, in downloadInput, wanted target, said servarr.Choice,
) (proposal, error) {
	last, err := s.LastChoice()
	if err != nil {
		return proposal{}, err
	}
	from := s.catalogs[wanted.kind]
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return proposal{}, err
	}
	defer done()
	unlock, err := s.lock(ctx, "title", wanted)
	if err != nil {
		return proposal{}, err
	}
	defer unlock()
	if err := s.claim(wanted); err != nil {
		return proposal{}, err
	}
	found, ok := s.listings.get(wanted)
	if !ok || time.Since(found.at) > listingAge {
		if found, err = s.list(ctx, from, wanted); err != nil {
			return proposal{}, err
		}
	}
	taken, err := from.taken(ctx, found.title)
	if err != nil {
		s.forget(ctx, from, proposal{wanted: wanted, title: found.title})
		return proposal{}, failed(from.service(), "check what the library has", err)
	}
	own, err := from.Resolution(ctx, found.title.id)
	if err != nil {
		s.forget(ctx, from, proposal{wanted: wanted, title: found.title})
		return proposal{}, failed(from.service(), "look up the quality of the title", err)
	}
	offers, beyond, err := choose(found.offers, taken)
	if err != nil {
		s.forget(ctx, from, proposal{wanted: wanted, title: found.title})
		return proposal{}, err
	}
	said.Audio = as(spoken(offers), said.Audio)
	proposed := proposal{
		id: rand.Text(), asked: in.String(), wanted: wanted, more: in.others(wanted.season),
		title: found.title, offers: offers,
		beyond: beyond, said: said, first: servarr.Choice{
			Resolution: cmp.Or(said.Resolution, own), // Never that of another title.
			Audio:      cmp.Or(said.Audio, last.Audio),
			Subtitles:  cmp.Or(said.Subtitles, last.Subtitles),
		},
	}
	s.proposals.Store(proposed.id, proposed)
	return proposed, nil
}

// choose returns what Radarr or Sonarr would accept themselves or, if there is nothing, what else
// can be downloaded. Cinema recordings have no resolution.
func choose(offers []offer, taken map[int]string) (chosen []offer, beyond bool, err error) {
	if len(offers) == 0 {
		return nil, false, problem("no indexer offers this now; one that just failed is left out " +
			"for a few minutes, so a later try may find it. Single episodes of older seasons often " +
			"only exist as a part of the whole season")
	}
	var others []offer
	for _, o := range offers {
		conflict := checkFree(o, taken)
		switch {
		case conflict != nil:
			err = conflict
		case len(o.Rejections) == 0:
			chosen = append(chosen, o)
		case o.Seeders > 0 && o.Quality.Resolution > 0:
			others = append(others, o)
		}
	}
	if len(chosen) > 0 {
		return chosen, false, nil
	}
	if len(others) > 0 {
		return others, true, nil
	}
	if numbers := slices.Sorted(maps.Keys(taken)); err != nil && numbers[0] > 0 {
		err = problem(fmt.Sprintf("nothing was started: every release that is offered brings an "+
			"episode that is there or on its way already, which mazu never replaces. These are: %v. "+
			"For the others, give their numbers as episodes", numbers))
	}
	if err == nil {
		err = problem("no release of this title can be downloaded now: they have no seeders or " +
			"are cinema recordings")
	}
	return nil, false, err
}

// withdraw forgets a proposal, and the title if only this proposal needed it: other seasons of a
// series may be there. Radarr and Sonarr can only search for what is in their library.
func (s *server) withdraw(ctx context.Context, refused proposal) {
	s.proposals.Delete(refused.id)
	if !refused.title.added {
		if !s.proposesOther(refused) {
			s.disclaim(refused.wanted)
		}
		return
	}
	from := s.catalogs[refused.wanted.kind]
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return // The title stays, but nothing looks for it.
	}
	defer done()
	unlock, err := s.lock(ctx, "title", refused.wanted)
	if err != nil {
		return
	}
	defer unlock()
	s.forget(ctx, from, refused)
}

// forget takes the title of refused out of the library if nothing else needs it, here or in
// another conversation. The caller holds the lock of the title, and its service is awake.
func (s *server) forget(ctx context.Context, from catalog, refused proposal) {
	if s.proposesOther(refused) || !s.disclaim(refused.wanted) || !refused.title.added {
		return
	}
	// The client may have given up already, which is why this runs.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
	defer cancel()
	unlock, err := s.lock(ctx, "queue", refused.wanted)
	if err != nil {
		return
	}
	defer unlock()
	if needed, err := from.needed(ctx, refused.title.id); err == nil && !needed {
		from.Forget(ctx, refused.title.id) // The same goes for a failure here.
	}
}

// lock lets one request at a time, of any conversation, work on a title, whatever the season.
// Purpose "title" is for changes to the title itself, as a search changes its quality profile and
// then restores it. "queue" is for starting downloads, which must see each other in the queue.
func (s *server) lock(ctx context.Context, purpose string, wanted target) (func(), error) {
	unlock, err := s.Lock(ctx, fmt.Sprintf("%s-%s-%d", purpose, wanted.kind, wanted.id))
	if err != nil {
		return nil, problem("another request for this title is still running; try again later")
	}
	return unlock, nil
}

// claim keeps other conversations from taking the title out of the library. The caller holds the
// lock of the title.
func (s *server) claim(wanted target) error {
	key := target{kind: wanted.kind, id: wanted.id}
	if _, ok := s.claims.get(key); ok {
		return nil
	}
	letGo, err := s.Claim(fmt.Sprintf("claim-%s-%d", wanted.kind, wanted.id))
	if err != nil {
		return err
	}
	s.claims.Store(key, letGo)
	return nil
}

// disclaim reports whether no other conversation claims the title. The next request searches again,
// as another conversation may take the title out of the library from now on.
func (s *server) disclaim(wanted target) (last bool) {
	s.listings.Clear()
	letGo, ok := s.claims.LoadAndDelete(target{kind: wanted.kind, id: wanted.id})
	return ok && letGo.(func() bool)()
}

// proposesOther reports whether the user can still agree to another part of the series.
func (s *server) proposesOther(refused proposal) bool {
	found := false
	s.proposals.Range(func(_, value any) bool {
		other := value.(proposal).wanted
		found = other.kind == refused.wanted.kind && other.id == refused.wanted.id &&
			other != refused.wanted
		return !found
	})
	return found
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
	unlock, err := s.lock(ctx, "queue", agreed.wanted)
	if err != nil {
		return downloadOutput{}, err
	}
	running, problems := grabAll(ctx, from, agreed.title, chosen)
	unlock()
	// Also after a failure: the download may have started in spite of it.
	if err := keepUntilImported(ctx, from.service()); err != nil {
		problems = append(problems, "the services may stop before the download is complete; "+
			"it goes on when they wake up")
	}
	if len(running) == 0 {
		return downloadOutput{}, problem(strings.Join(problems, "\n"))
	}
	took := agreed.taken(answer)
	if len(problems) == 0 {
		s.SaveChoice(took) // Without it, the next form only starts elsewhere.
	}
	if err := s.keepQuality(ctx, from, agreed, took.Resolution); err != nil {
		problems = append(problems, "the download runs, but the quality was not saved for later "+
			"episodes: "+err.Error())
	}
	if subtitles != nil {
		if err := s.wantSubtitles(ctx, from, agreed, *subtitles); err != nil {
			problems = append(problems, "the download runs, but the subtitle language was not "+
				"saved: "+err.Error())
		}
	}
	next := "Tell the user what was chosen, with its size and seeders. Call status to follow the " +
		"download."
	s.agreed.Delete(agreed.wanted)
	if len(agreed.more) > 0 {
		for _, season := range agreed.more {
			other := agreed.wanted
			other.season = season
			s.agreed.Store(other, took)
		}
		next = "Now call download for " + seasonList(agreed.more) + ", one after the other, " +
			"without more_seasons: the user agreed to them already. " + next
	}
	out := agreed.output(started, next)
	out.Releases, out.Problems = describeAll(running), problems
	return out, nil
}

// keepQuality makes the title keep to what the user chose, for the episodes that air later.
func (s *server) keepQuality(
	ctx context.Context, from catalog, agreed proposal, resolution int,
) error {
	unlock, err := s.lock(ctx, "title", agreed.wanted)
	if err != nil {
		return err
	}
	defer unlock()
	if err := from.SetResolution(ctx, agreed.title.id, resolution); err != nil {
		return failed(from.service(), "save the quality of the title", err)
	}
	return nil
}

// wantSubtitles marks the title with a tag that Bazarr follows once it is in the library.
func (s *server) wantSubtitles(
	ctx context.Context, from catalog, agreed proposal, language bazarr.Language,
) error {
	done, err := s.wake(ctx, "bazarr")
	if err != nil {
		return err
	}
	defer done()
	unlockLanguages, err := s.Lock(ctx, "languages") // Offer rewrites the whole list.
	if err != nil {
		return failed("bazarr", "prepare the language", err)
	}
	err = s.Bazarr.Offer(ctx, language)
	unlockLanguages()
	if err != nil {
		return failed("bazarr", "prepare the language", err)
	}
	unlock, err := s.lock(ctx, "title", agreed.wanted)
	if err != nil {
		return err
	}
	defer unlock()
	if err := from.SetTag(ctx, agreed.title.id, bazarr.TagPrefix, language.Tag()); err != nil {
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
