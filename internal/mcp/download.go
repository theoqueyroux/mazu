package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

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

	Episodes []int `json:"episodes,omitempty" jsonschema:"their numbers; omit for whole seasons"`
	Seasons  []int `json:"seasons,omitempty" jsonschema:"all of this request, if they said any"`

	Quality   string        `json:"quality,omitempty" jsonschema:"720p, 1080p or 4K, if they said it"`
	Audio     string        `json:"audio,omitempty" jsonschema:"English name of a language, or Any"`
	Subtitles string        `json:"subtitles,omitempty" jsonschema:"languages, or As set in Bazarr"`
	Source    string        `json:"source,omitempty" jsonschema:"No Blu-ray, if they said it; or Any"`
	Codec     string        `json:"codec,omitempty" jsonschema:"x265 or x264, if they said it; or Any"`
	Confirm   *confirmation `json:"confirm,omitempty" jsonschema:"only after the user answered"`
}

// confirmation names what the user agreed to. Only one from a proposal can match it.
type confirmation struct {
	Proposal string            `json:"proposal_id"`
	Title    servarr.Untrusted `json:"untrusted_title"`
	Season   *int              `json:"season,omitempty" jsonschema:"if there were seasons to choose"`
	Agreed   bool              `json:"agreed" jsonschema:"false if they said no"`

	Quality   string `json:"quality,omitempty" jsonschema:"only if they asked for another"`
	Audio     string `json:"audio,omitempty" jsonschema:"only if they asked for another"`
	Subtitles string `json:"subtitles,omitempty" jsonschema:"all, only if they asked for others"`
	Source    string `json:"source,omitempty" jsonschema:"No Blu-ray or Any, only if they asked"`
	Codec     string `json:"codec,omitempty" jsonschema:"x265, x264 or Any, only if they asked"`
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
	Season   *int              `json:"season,omitempty"`
	Episodes []int             `json:"episodes,omitempty"`
	More     []int             `json:"more_seasons,omitempty"`
	Releases []release         `json:"releases,omitempty" jsonschema:"what was started"`
	Next     string            `json:"next"`
	Problems []string          `json:"problems,omitempty"`

	Questions []question `json:"untrusted_questions,omitempty" jsonschema:"ask them as they are"`
}

// proposal is a download that waits for the user's answer.
type proposal struct {
	id     string
	at     time.Time
	asked  string // The request, in the words of the client.
	wanted target
	more   []int // Other seasons that the answer is for too.
	title  title
	offers []offer        // Any of them may be downloaded; best first.
	said   servarr.Choice // By the user, with the request.
	first  servarr.Choice // To offer first: said, or taken last; the title has its quality.
	listed []offer        // All that the indexers have, for other limits.
	there  map[int]string // Episodes that no release may bring, with the reason.
	beyond bool           // The offers are outside the limits, because nothing is within them.
	own    bazarr.Set     // The subtitles that mazu gave the title before.
	kept   servarr.Choice // The quality that the title keeps to since before.

	usualSubtitles string // What "As set in Bazarr" means for the title now, if known.

	// recount is recountShown, or nil where nobody sees a list.
	recount func(context.Context, <-chan []int, func(line int) []offer, func())
}

func (p proposal) output(state downloadState, next string) downloadOutput {
	out := downloadOutput{State: state, Title: p.title.name, Year: p.title.year, Next: next}
	if p.wanted.kind == series {
		out.Season, out.Episodes, out.More = &p.wanted.season, p.title.episodes, p.more
	}
	return out
}

func (s *server) download(ctx context.Context, in downloadInput) (downloadOutput, error) {
	said, err := in.said()
	if err != nil {
		return downloadOutput{}, err
	}
	if in.Confirm != nil {
		if pick, ok := s.picks.get(in.Confirm.Proposal); ok {
			return s.picked(ctx, in, pick)
		}
		return s.downloadConfirmed(ctx, in.String(), *in.Confirm)
	}
	s.warmSubtitles(ctx)
	pick, err := s.candidates(ctx, in, said)
	if err != nil {
		return downloadOutput{}, err
	}
	if len(pick.titles) > 1 || len(pick.seasons) > 1 {
		return s.askWhich(ctx, pick)
	}
	wanted := pick.target(pick.titles[0], pick.seasons[0])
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
		said.Subtitles != "" && said.Subtitles != took.Subtitles ||
		said.Source != "" && said.Source != took.Source ||
		said.Codec != "" && said.Codec != took.Codec
	if ok && !changed {
		return s.downloadChosen(ctx, in, wanted, took, true)
	}
	return s.downloadChosen(ctx, in, wanted, said, false)
}

// downloadChosen asks about the title, or starts it if the user agreed to all of it and it is
// there as they want it.
func (s *server) downloadChosen(
	ctx context.Context, in downloadInput, wanted target, said servarr.Choice, agreed bool,
) (downloadOutput, error) {
	proposed, err := s.propose(ctx, in, wanted, said)
	if err != nil {
		return downloadOutput{}, err
	}
	if agreed && !proposed.beyond && !proposed.missing() {
		return s.start(ctx, proposed, choice{})
	}
	if proposed.complete(choice{}).Subtitles == usualSubtitles {
		proposed.usualSubtitles = s.usualLanguages(ctx, wanted.kind, proposed.title.id)
	}
	// The new question takes back an earlier yes, also if nobody answers it.
	for _, season := range append([]int{wanted.season}, proposed.more...) {
		other := wanted
		other.season = season
		s.agreed.Delete(other)
	}
	out := proposed.output(needsChoice, askOnce)
	out.Proposal, out.Questions = proposed.id, []question{proposed.question()}
	return out, nil
}

const noDownload = "The user said no. Nothing was started."

const askOnce = "Nothing was started. Ask the user the untrusted_questions, all at once and " +
	"nothing else, even if they said everything. " + askYourself + " Then call download again with " +
	"the same arguments and confirm: this proposal_id, the untrusted_title and season that they " +
	"mean, and whether they agreed. If they typed a change, that is a yes to the rest: give it in " +
	"confirm and do not ask again. Confirm a no too, which tidies up."

// warmSubtitles wakes Bazarr while the indexers search, because the question names the languages
// that it has set. start needs it too, if the user chooses others.
func (s *server) warmSubtitles(ctx context.Context) {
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
	if !confirm.Agreed {
		s.withdraw(ctx, proposed)
		return proposed.output(declined, noDownload), nil
	}
	answer := choice{confirm.Quality, confirm.Audio, confirm.Subtitles}
	if confirm.Source != "" || confirm.Codec != "" {
		said, err := downloadInput{Source: confirm.Source, Codec: confirm.Codec}.said()
		if err != nil {
			return downloadOutput{}, err
		}
		// The yes to the rest is for what the question named, not for the usual of what is left.
		shown := proposed.complete(choice{})
		if proposed, err = proposed.within(said); err != nil {
			return downloadOutput{}, err
		}
		answer.Quality = cmp.Or(answer.Quality, shown.Quality)
		answer.Audio = cmp.Or(answer.Audio, shown.Audio)
	}
	return s.start(ctx, proposed, answer)
}

func (p proposal) name() string {
	name := titled(string(p.title.name), p.title.year)
	if p.wanted.kind == series {
		name += ", " + part(p.wanted.season, p.title.episodes)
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
	own, err := from.Quality(ctx, found.title.id)
	if err != nil {
		s.forget(ctx, from, proposal{wanted: wanted, title: found.title})
		return proposal{}, failed(from.service(), "look up the quality of the title", err)
	}
	languages, err := ownLanguages(ctx, from, found.title.id)
	if err != nil {
		s.forget(ctx, from, proposal{wanted: wanted, title: found.title})
		return proposal{}, failed(from.service(), "look up the subtitles of the title", err)
	}
	limits := servarr.Choice{
		Source: cmp.Or(said.Source, own.Source), Codec: cmp.Or(said.Codec, own.Codec),
	}
	offers, beyond, err := chooseWithin(limits, found.offers, taken)
	if err != nil {
		s.forget(ctx, from, proposal{wanted: wanted, title: found.title})
		return proposal{}, err
	}
	said.Audio = as(spoken(offers), said.Audio)
	proposed := proposal{
		id: rand.Text(), at: time.Now(), asked: in.String(), wanted: wanted,
		more: in.others(wanted.season), title: found.title, offers: offers,
		listed: found.offers, there: taken, beyond: beyond, own: languages, kept: own, said: said,
		first: servarr.Choice{
			Resolution: cmp.Or(said.Resolution, own.Resolution), // Never that of another title.
			Audio:      cmp.Or(said.Audio, last.Audio),
			Subtitles:  cmp.Or(said.Subtitles, languages.String(), namedSubtitles(last.Subtitles)),
			Source:     limits.Source, Codec: limits.Codec,
		},
	}
	s.proposals.Store(proposed.id, proposed)
	return proposed, nil
}

// chooseWithin is choose for what the user wants besides the resolution. It never offers anything
// else instead.
func chooseWithin(
	limits servarr.Choice, offers []offer, taken map[int]string,
) (chosen []offer, beyond bool, err error) {
	within := func(limits servarr.Choice) ([]offer, bool, error) {
		return choose(slices.DeleteFunc(slices.Clone(offers), func(o offer) bool {
			return !limits.Allows(o.Release)
		}), taken)
	}
	if chosen, beyond, err = within(limits); err == nil {
		return chosen, beyond, nil
	}
	if _, _, err := choose(offers, taken); err != nil {
		return nil, false, err
	}
	var missing []string
	for _, one := range []servarr.Choice{{Source: limits.Source}, {Codec: limits.Codec}} {
		if _, _, err := within(one); err != nil {
			missing = append(missing, one.Limits()...)
		}
	}
	text := strings.Join(missing, " and none with ")
	if len(missing) == 0 {
		text = strings.Join(limits.Limits(), " and ") + " together"
	}
	return nil, false, problem("there are releases, but none with " + text + ", which the user " +
		"wants, so nothing was started. Source or codec Any allows the others")
}

// within is the same proposal after the user typed another source or codec as the answer.
func (p proposal) within(said servarr.Choice) (proposal, error) {
	limits := p.first
	limits.Source = cmp.Or(said.Source, limits.Source)
	limits.Codec = cmp.Or(said.Codec, limits.Codec)
	offers, beyond, err := chooseWithin(limits, p.listed, p.there)
	if err != nil {
		return p, err
	}
	if beyond && !p.beyond {
		return p, problem("what there is like that has a drawback that the user does not know, so " +
			"nothing was started; call download without confirm and with this source and codec, for " +
			"a new question")
	}
	p.offers, p.beyond, p.first = offers, beyond, limits
	return p, nil
}

// choose returns what Radarr or Sonarr would accept themselves or, if there is nothing, what else
// can be downloaded. Dubs come along for a user who wants one. Cinema recordings have no
// resolution.
func choose(offers []offer, taken map[int]string) (chosen []offer, beyond bool, err error) {
	if len(offers) == 0 {
		return nil, false, problem("no indexer offers this now; one that just failed is left out " +
			"for a few minutes, so a later try may find it. Single episodes of older seasons often " +
			"only exist as a part of the whole season")
	}
	var dubs, others []offer
	for _, o := range offers {
		conflict := checkFree(o, taken)
		switch {
		case conflict != nil:
			err = conflict
		case len(o.Rejections) == 0:
			chosen = append(chosen, o)
		case o.Seeders > 0 && o.Quality.Resolution > 0:
			others = append(others, o)
			if o.IsDub() {
				o.dub = true
				dubs = append(dubs, o)
			}
		}
	}
	if len(chosen) > 0 {
		return append(chosen, dubs...), false, nil
	}
	if len(others) > 0 {
		return others, true, nil
	}
	if numbers := slices.Sorted(maps.Keys(taken)); err != nil && numbers[0] > 0 {
		err = problem(fmt.Sprintf("nothing was started: every release that is offered brings an "+
			"episode that mazu would replace, which it never does: %s. For the others, "+
			"give their numbers as episodes", whatIsThere(numbers, taken)))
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

// proposesOther reports whether the user can still agree to another part of the series, or to the
// same in a newer question. An older one was given up.
func (s *server) proposesOther(refused proposal) bool {
	found := false
	s.proposals.Range(func(_, value any) bool {
		other := value.(proposal)
		found = other.wanted.kind == refused.wanted.kind && other.wanted.id == refused.wanted.id &&
			(other.wanted != refused.wanted || other.at.After(refused.at))
		return !found
	})
	return found
}

// checkFree refuses what is there already: an import would delete the video it replaces.
func checkFree(o offer, taken map[int]string) error {
	if there := whatIsThere(o.episodes, taken); there != "" {
		return problem(there + "; nothing was started")
	}
	return nil
}

// seasonTaken refuses a season of which every episode is taken.
func seasonTaken(season int, taken map[int]string) error {
	numbers := slices.Sorted(maps.Keys(taken))
	reason := taken[numbers[0]]
	if slices.ContainsFunc(numbers, func(n int) bool { return taken[n] != reason }) {
		return problem(fmt.Sprintf("season %d: %s; nothing was started", season,
			whatIsThere(numbers, taken)))
	}
	return problem(fmt.Sprintf("season %d is %s; nothing was started", season, reason))
}

// whatIsThere says which of the episodes are in the library and which are on their way, if any.
func whatIsThere(episodes []int, taken map[int]string) string {
	var parts []string
	for _, reason := range []string{inLibrary, downloading} {
		var same []int
		for _, number := range episodes {
			if taken[number] == reason {
				same = append(same, number)
			}
		}
		switch {
		case len(same) == 0:
		case same[0] == 0:
			parts = append(parts, "this title is "+reason)
		case len(same) == 1:
			parts = append(parts, fmt.Sprintf("episode %d is %s", same[0], reason))
		default:
			parts = append(parts, "episodes "+joinEpisodes(same)+" are "+reason)
		}
	}
	return strings.Join(parts, "; ")
}

// start downloads what the user chose. It finishes even if the client leaves, so that
// no download is left behind without a unit that keeps its service up.
func (s *server) start(
	ctx context.Context, agreed proposal, answer choice,
) (downloadOutput, error) {
	out, _, err := s.begin(ctx, agreed, answer)
	return out, err
}

// begin is start, and also returns what runs now.
func (s *server) begin(
	ctx context.Context, agreed proposal, answer choice,
) (downloadOutput, []offer, error) {
	chosen, subtitles, err := agreed.pick(answer)
	if err != nil {
		return downloadOutput{}, nil, err
	}
	s.starting.Add(1)
	defer s.starting.Done()
	if _, first := s.proposals.LoadAndDelete(agreed.id); !first {
		return downloadOutput{}, nil, problem("this proposal was used already")
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), startTimeout)
	defer cancel()
	from := s.catalogs[agreed.wanted.kind]
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return downloadOutput{}, nil, err
	}
	defer done()
	unlock, err := s.lock(ctx, "queue", agreed.wanted)
	if err != nil {
		return downloadOutput{}, nil, err
	}
	running, problems := grabAll(ctx, from, agreed.title, chosen)
	if len(problems) > 0 {
		s.listings.Clear() // The next question needs what the indexers have now.
	}
	unlock()
	// Also after a failure: the download may have started in spite of it.
	if err := keepUntilImported(ctx, from.service()); err != nil {
		problems = append(problems, "the services may stop before the download is complete; "+
			"it goes on when they wake up")
	}
	if len(running) == 0 {
		return downloadOutput{}, nil, problem(strings.Join(problems, "\n"))
	}
	took := agreed.taken(answer)
	if len(problems) == 0 {
		s.saveChoice(agreed, took) // Without it, the next question only starts elsewhere.
	}
	if err := s.keepQuality(ctx, from, agreed, took); err != nil {
		problems = append(problems, "the download runs, but the quality was not saved for later "+
			"episodes: "+err.Error())
	}
	if err := s.wantSubtitles(ctx, from, agreed, subtitles); err != nil {
		problems = append(problems, "the download runs, but the subtitle languages were not "+
			"saved: "+err.Error())
	}
	next := "Tell the user what was chosen, with its size and seeders. Call status to follow the " +
		"download."
	if len(subtitles) > 0 || namedSubtitles(agreed.usualSubtitles) != "" {
		next += " Bazarr looks for the subtitles only once the video is in the library, and may find " +
			"none: do not promise them."
	}
	s.agreed.Delete(agreed.wanted)
	if len(agreed.more) > 0 {
		for _, season := range agreed.more {
			other := agreed.wanted
			other.season = season
			s.agreed.Store(other, took)
		}
		next = fmt.Sprintf("Now call download for %s, one after the other, with id %d and one of "+
			"them in seasons: the user agreed to them already. ", seasonList(agreed.more),
			agreed.wanted.id) + next
	}
	out := agreed.output(started, next)
	out.Releases, out.Problems = describeAll(running), problems
	return out, running, nil
}

// saveChoice leaves out the subtitles that the title had before: they are not for other titles.
func (s *server) saveChoice(agreed proposal, took servarr.Choice) {
	if agreed.own != nil && took.Subtitles == agreed.own.String() {
		last, err := s.LastChoice()
		if err != nil {
			return
		}
		took.Subtitles = last.Subtitles
	}
	s.SaveChoice(took)
}

// keepQuality makes the title keep to what the user chose, for the episodes that air later.
func (s *server) keepQuality(
	ctx context.Context, from catalog, agreed proposal, took servarr.Choice,
) error {
	unlock, err := s.lock(ctx, "title", agreed.wanted)
	if err != nil {
		return err
	}
	defer unlock()
	if err := from.SetQuality(ctx, agreed.title.id, took); err != nil {
		return failed(from.service(), "save the quality of the title", err)
	}
	return nil
}

// errNotOffered is worded for assistants.
const errNotOffered = problem("no indexer offers anymore what the user agreed to, so it was not " +
	"started; call download again without confirm, for a new question")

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
		if errors.Is(err, servarr.ErrGone) {
			err = errNotOffered
		}
		if errors.Is(err, servarr.ErrNotListed) {
			problems = append(problems, "the download started, but "+from.service()+
				" may take a minute to list it")
		} else if err != nil {
			problems = append(problems, failed(from.service(), "start the download", err).Error())
			continue
		}
		running = append(running, o)
	}
	return running, problems
}
