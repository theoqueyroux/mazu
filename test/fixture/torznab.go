package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	torrentType      = "application/x-bittorrent"
	torznabNamespace = "http://torznab.com/schemas/2015/feed"
)

// Newznab error codes, which Torznab reuses.
const (
	errorIncorrectParameter = 201
	errorNoSuchFunction     = 202
)

const capabilities = `<?xml version="1.0" encoding="UTF-8"?>
<caps>
  <server title="projpira fixture"/>
  <limits default="100" max="100"/>
  <searching>
    <search available="yes" supportedParams="q"/>
    <tv-search available="yes" supportedParams="q,season,ep,imdbid,tmdbid,tvdbid"/>
    <movie-search available="yes" supportedParams="q,imdbid,tmdbid"/>
  </searching>
  <categories>
    <category id="2000" name="Movies"><subcat id="2040" name="HD"/></category>
    <category id="5000" name="TV"><subcat id="5040" name="HD"/></category>
  </categories>
</caps>
`

type rss struct {
	XMLName   xml.Name `xml:"rss"`
	Version   string   `xml:"version,attr"`
	Namespace string   `xml:"xmlns:torznab,attr"`
	Title     string   `xml:"channel>title"`
	Items     []item   `xml:"channel>item"`
}

type item struct {
	Title     string      `xml:"title"`
	GUID      string      `xml:"guid"`
	Link      string      `xml:"link"`
	Published string      `xml:"pubDate"`
	Size      int64       `xml:"size"`
	Enclosure enclosure   `xml:"enclosure"`
	Attrs     []attribute `xml:"torznab:attr"`
}

type enclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type attribute struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type torznabError struct {
	XMLName     xml.Name `xml:"error"`
	Code        int      `xml:"code,attr"`
	Description string   `xml:"description,attr"`
}

func (s *webServer) torznab(w http.ResponseWriter, r *http.Request) {
	log.Printf("indexer query %s", r.URL.RawQuery)
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	query := r.URL.Query()
	switch query.Get("t") {
	case "caps":
		w.Write([]byte(capabilities))
	case "search", "movie", "tvsearch":
		s.search(w, query)
	default:
		writeXML(w, torznabError{Code: errorNoSuchFunction, Description: "No such function"})
	}
}

func (s *webServer) search(w http.ResponseWriter, query url.Values) {
	filter, err := parseFilter(query)
	if err != nil {
		writeXML(w, torznabError{Code: errorIncorrectParameter, Description: err.Error()})
		return
	}
	feed := rss{Version: "2.0", Namespace: torznabNamespace, Title: "projpira fixture"}
	for _, t := range s.torrents {
		if filter.offset == 0 && filter.matches(t.release) {
			feed.Items = append(feed.Items, s.item(t))
		}
	}
	writeXML(w, feed)
}

func writeXML(w http.ResponseWriter, value any) {
	content, err := xml.MarshalIndent(value, "", "  ")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Write(append([]byte(xml.Header), content...))
}

func (s *webServer) item(t *torrent) item {
	link := fmt.Sprintf("%s/torrents/%x", s.baseURL, t.hash)
	attrs := []attribute{
		{"category", strconv.Itoa(t.category / 1000 * 1000)},
		{"category", strconv.Itoa(t.category)},
		{"seeders", "1"},
		{"peers", "1"},
		{"infohash", fmt.Sprintf("%x", t.hash)},
		{"downloadvolumefactor", "0"},
		{"imdb", fmt.Sprintf("%07d", t.imdb)},
		{"tmdbid", strconv.Itoa(t.tmdb)},
	}
	if t.tvdb != 0 {
		attrs = append(attrs, attribute{"tvdbid", strconv.Itoa(t.tvdb)})
	}
	return item{
		Title:     t.title,
		GUID:      link,
		Link:      link,
		Published: time.Now().Add(-time.Hour).Format(time.RFC1123Z),
		Size:      t.size,
		Enclosure: enclosure{URL: link, Length: t.size, Type: torrentType},
		Attrs:     attrs,
	}
}

// filter holds the search parameters. Zero numbers match everything.
type filter struct {
	function                          string
	words                             []string
	categories                        []int
	imdb, tmdb, tvdb, season, episode int
	offset                            int
}

func parseFilter(query url.Values) (filter, error) {
	f := filter{function: query.Get("t"), words: words(query.Get("q"))}
	for name, target := range map[string]*int{
		"imdbid": &f.imdb,
		"tmdbid": &f.tmdb,
		"tvdbid": &f.tvdb,
		"season": &f.season,
		"ep":     &f.episode,
		"offset": &f.offset,
	} {
		if err := parseNumber(strings.TrimPrefix(query.Get(name), "tt"), target); err != nil {
			return f, fmt.Errorf("incorrect parameter: %s", name)
		}
	}
	for text := range strings.SplitSeq(query.Get("cat"), ",") {
		var category int
		if err := parseNumber(text, &category); err != nil {
			return f, errors.New("incorrect parameter: cat")
		}
		if category != 0 {
			f.categories = append(f.categories, category)
		}
	}
	return f, nil
}

func parseNumber(text string, target *int) error {
	if text == "" {
		return nil
	}
	number, err := strconv.ParseUint(text, 10, 31)
	*target = int(number)
	return err
}

func (f filter) matches(r release) bool {
	return f.matchesCategory(r.category) &&
		(f.function != "movie" || r.category == categoryMoviesHD) &&
		(f.function != "tvsearch" || r.category == categoryTVHD) &&
		matchesNumber(f.imdb, r.imdb) &&
		matchesNumber(f.tmdb, r.tmdb) &&
		matchesNumber(f.tvdb, r.tvdb) &&
		matchesNumber(f.season, r.season) &&
		matchesNumber(f.episode, r.episode) &&
		containsAll(words(r.title), f.words)
}

func (f filter) matchesCategory(category int) bool {
	return len(f.categories) == 0 ||
		slices.Contains(f.categories, category) ||
		slices.Contains(f.categories, category/1000*1000)
}

func matchesNumber(wanted, actual int) bool { return wanted == 0 || wanted == actual }

func containsAll(have, wanted []string) bool {
	return !slices.ContainsFunc(wanted, func(word string) bool {
		return !slices.Contains(have, word)
	})
}

func words(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}
