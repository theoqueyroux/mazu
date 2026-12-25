package mcp

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/theoqueyroux/mazu/internal/bazarr"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

type subtitlesInput struct {
	Kind   kind   `json:"kind"`
	ID     int    `json:"id" jsonschema:"id from search"`
	Add    string `json:"add,omitempty" jsonschema:"languages, such as English, French"`
	Remove string `json:"remove,omitempty" jsonschema:"the same"`
}

type subtitlesOutput struct {
	Title     servarr.Untrusted `json:"untrusted_title"`
	Year      int               `json:"year,omitempty"`
	Languages string            `json:"languages" jsonschema:"all to look for, there or not"`
	Subtitles []subtitles       `json:"subtitles" jsonschema:"what is really there"`
	Next      string            `json:"next"`

	change subtitleChange
	untold bool // Which subtitles are there is unknown.
}

// subtitleChange is what follows from a change of the languages.
type subtitleChange int

const (
	noChange       subtitleChange = iota
	changeWaits                   // For the video.
	changeSearches                // Bazarr looks for them now.
	changeSaved                   // The search did not start.
)

// languages reads what to add and remove. Both are nil if the user only asks what is there.
func (in subtitlesInput) languages() (added, removed bazarr.Set, err error) {
	added, removed = bazarr.Parse(in.Add), bazarr.Parse(in.Remove)
	if in.Add != "" && added == nil || in.Remove != "" && removed == nil {
		return nil, nil, unknownSubtitles("")
	}
	return added, removed, nil
}

// changeSubtitles adds languages to a title of the library or removes some. It asks nothing, as it
// can be undone: no file is deleted. With neither, it only tells what the title has.
func (s *server) changeSubtitles(ctx context.Context, in subtitlesInput) (subtitlesOutput, error) {
	added, removed, err := in.languages()
	if err != nil {
		return subtitlesOutput{}, err
	}
	from := s.catalogs[in.Kind]
	done, err := s.wakeEach(ctx, from.service(), "bazarr")
	if err != nil {
		return subtitlesOutput{}, err
	}
	defer done()
	// A download in another conversation may set the languages of the same title.
	unlock, err := s.lock(ctx, "title", target{kind: in.Kind, id: in.ID})
	if err != nil {
		return subtitlesOutput{}, err
	}
	defer unlock()
	found, err := from.known(ctx, in.ID)
	if errors.Is(err, servarr.ErrNoTitle) {
		return subtitlesOutput{}, problem("this title is not in the library; search gives the id of " +
			"what is, and download takes the subtitles for something new")
	}
	if err != nil {
		return subtitlesOutput{}, failed(from.service(), "look for the title", err)
	}
	languages, imported, err := s.languages(ctx, from, found.id)
	if err != nil {
		return subtitlesOutput{}, err
	}
	out := subtitlesOutput{Title: found.name, Year: found.year}
	if added == nil && removed == nil {
		out.Next = "Nothing was changed. " + tellSubtitles
		return s.withStock(ctx, from, found.id, languages, false, out)
	}
	languages = languages.With(added).Without(removed)
	if len(languages) == 0 {
		return subtitlesOutput{}, problem("nothing was changed, as no language would be left; add " +
			"another one at the same time")
	}
	if err := s.setLanguages(ctx, from, found.id, languages); err != nil {
		return subtitlesOutput{}, err
	}
	out.change = changeWaits
	out.Next = "Tell the user all the languages. Bazarr looks for them once the video is in the " +
		"library, and may find none."
	if imported {
		out.change = changeSearches
		out.Next = "Tell the user all the languages, and which are there. Bazarr looks for the " +
			"missing ones now, which takes some minutes, and may find none: call subtitles again " +
			"without add and remove to see. Files that are there stay."
		if err := supervisor.Check(ctx, "bazarr"); err != nil {
			imported, out.change = false, changeSaved
			out.Next = "Tell the user all the languages, and which are there. They are saved, but " +
				"Bazarr did not start to look for them; it does with the next download."
		}
	}
	told, err := s.withStock(ctx, from, found.id, languages, imported, out)
	if err != nil {
		// An error would hide that the languages are saved.
		out.Languages, out.Subtitles, out.untold = languages.String(), []subtitles{}, true
		out.Next += " The languages are saved, but mazu cannot tell yet which subtitles are there: " +
			"say so, and call subtitles again without add and remove to see."
		return out, nil
	}
	return told, nil
}

// withStock adds which subtitles are there. A search that was just started counts as running.
func (s *server) withStock(
	ctx context.Context, from catalog, titleID int, languages bazarr.Set, started bool,
	out subtitlesOutput,
) (subtitlesOutput, error) {
	stock, searching, err := s.stock(ctx, from, titleID)
	if err != nil {
		return subtitlesOutput{}, err
	}
	out.Languages = languages.String()
	out.Subtitles = compare(languages, stock, searching || started)
	return out, nil
}

// ownLanguages returns what mazu gave a title before, or nothing. The service must be awake.
func ownLanguages(ctx context.Context, from catalog, titleID int) (bazarr.Set, error) {
	tag, err := from.Tag(ctx, titleID, bazarr.TagPrefix)
	if err != nil || tag == "" {
		return nil, err
	}
	return bazarr.ParseTag(tag), nil
}

// keptLanguages is ownLanguages for a title that may not be in the library.
func (s *server) keptLanguages(ctx context.Context, of match) (bazarr.Set, error) {
	from := s.catalogs[of.Kind]
	done, err := s.wake(ctx, from.service())
	if err != nil {
		return nil, err
	}
	defer done()
	found, err := from.known(ctx, of.ID)
	if errors.Is(err, servarr.ErrNoTitle) {
		return nil, nil
	}
	var languages bazarr.Set
	if err == nil {
		languages, err = ownLanguages(ctx, from, found.id)
	}
	if err != nil {
		return nil, failed(from.service(), "look up the subtitles of the title", err)
	}
	return languages, nil
}

// languages prefers the tag, which Bazarr only follows once it knows the title. It also tells
// whether Bazarr does. Both services must be awake.
func (s *server) languages(
	ctx context.Context, from catalog, titleID int,
) (languages bazarr.Set, known bool, err error) {
	languages, known, err = s.Bazarr.Languages(ctx, from.subtitles(), titleID)
	if err != nil {
		return nil, false, failed("bazarr", "tell the languages of the title", err)
	}
	tag, err := from.Tag(ctx, titleID, bazarr.TagPrefix)
	if err != nil {
		return nil, false, failed(from.service(), "tell the languages of the title", err)
	}
	if tag != "" {
		languages = bazarr.ParseTag(tag)
	}
	return languages, known, nil
}

// wantSubtitles sets the languages of a title that was just started. Without any, the title gets
// what is set in Bazarr, which only needs a change if mazu gave it others before.
func (s *server) wantSubtitles(
	ctx context.Context, from catalog, agreed proposal, languages bazarr.Set,
) error {
	if len(languages) == 0 {
		tag, err := from.Tag(ctx, agreed.title.id, bazarr.TagPrefix)
		if err != nil {
			return failed(from.service(), "tell the languages of the title", err)
		}
		if tag == "" {
			return nil
		}
	}
	done, err := s.wake(ctx, "bazarr")
	if err != nil {
		return err
	}
	defer done()
	unlock, err := s.lock(ctx, "title", agreed.wanted)
	if err != nil {
		return err
	}
	defer unlock()
	if len(languages) == 0 {
		return s.resetLanguages(ctx, from, agreed.title.id)
	}
	return s.setLanguages(ctx, from, agreed.title.id, languages)
}

// resetLanguages takes back what setLanguages did. The tag goes last, so that a later try still
// finds what an interrupted one left.
func (s *server) resetLanguages(ctx context.Context, from catalog, titleID int) error {
	if err := s.Bazarr.AssignDefault(ctx, from.subtitles(), titleID); err != nil {
		return failed("bazarr", "change the title", err)
	}
	if err := from.SetTag(ctx, titleID, bazarr.TagPrefix, ""); err != nil {
		return failed(from.service(), "remove the mark of the title", err)
	}
	return nil
}

// setLanguages marks the title with a tag, which Bazarr follows once the title is in the library,
// and tells Bazarr directly in case it is. The caller holds the lock of the title.
func (s *server) setLanguages(
	ctx context.Context, from catalog, titleID int, languages bazarr.Set,
) error {
	unlock, err := s.Lock(ctx, "languages") // Offer rewrites the whole list.
	if err != nil {
		return failed("bazarr", "prepare the languages", err)
	}
	profileID, err := s.Bazarr.Offer(ctx, languages)
	unlock()
	if err != nil {
		return failed("bazarr", "prepare the languages", err)
	}
	if err := from.SetTag(ctx, titleID, bazarr.TagPrefix, languages.Tag()); err != nil {
		return failed(from.service(), "mark the title", err)
	}
	if err := s.Bazarr.Assign(ctx, from.subtitles(), titleID, profileID); err != nil {
		return failed("bazarr", "change the title", err)
	}
	return nil
}

// usualTimeout is for a Bazarr that does not start: the question can do without the languages.
const usualTimeout = 30 * time.Second

// usualLanguages names what a title gets if the user chooses no subtitles, or returns "" if Bazarr
// does not tell. The ID is that of Radarr or Sonarr, or 0 for a title that they do not have.
func (s *server) usualLanguages(ctx context.Context, kind kind, titleID int) string {
	ctx, cancel := context.WithTimeout(ctx, usualTimeout)
	defer cancel()
	from := s.catalogs[kind]
	done, err := s.wake(ctx, "bazarr")
	if err != nil {
		return ""
	}
	defer done()
	if titleID != 0 {
		tag, err := from.Tag(ctx, titleID, bazarr.TagPrefix)
		if err != nil {
			return ""
		}
		if tag != "" {
			titleID = 0 // wantSubtitles gives it those of a new title again.
		}
	}
	languages, _, err := s.Bazarr.Languages(ctx, from.subtitles(), titleID)
	if err != nil {
		return ""
	}
	return cmp.Or(languages.String(), noSubtitles)
}

// shownSubtitles puts the languages in place of words that only say where they are set.
func (p proposal) shownSubtitles(chosen string) string {
	if chosen == usualSubtitles {
		return cmp.Or(p.usualSubtitles, usualSubtitles)
	}
	return chosen
}
