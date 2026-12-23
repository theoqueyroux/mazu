package main

import (
	"io"
	"strings"
)

const (
	categoryMoviesHD = 2040
	categoryTVHD     = 5040
)

// release is what the indexer lists. Season and episode are zero for a film.
type release struct {
	title            string
	category         int
	imdb, tmdb, tvdb int
	season, episode  int
	files            []file
}

type file struct {
	name    string
	size    int64
	content io.ReaderAt
}

func textFile(name, text string) file {
	return file{name: name, size: int64(len(text)), content: strings.NewReader(text)}
}

const (
	filmTitle    = "Night.of.the.Living.Dead.1968.1080p.WEB-DL.AAC2.0.H.264-FIXTURE"
	episodeTitle = "The.Beverly.Hillbillies.S01E01.1080p.WEB-DL.AAC2.0.H.264-FIXTURE"
)

// The film comes with a French subtitle, so that Bazarr still has to find an English one.
const (
	bundledSubtitle = "1\n00:00:01,000 --> 00:10:00,000\nprojpira bundled subtitle\n"
	foundSubtitle   = "1\n00:00:01,000 --> 00:10:00,000\nprojpira found subtitle\n"
)

// releases describes a film with files that must not all be imported, and a plain episode.
func releases(video io.ReaderAt, size int64) []release {
	return []release{
		{
			title:    filmTitle,
			category: categoryMoviesHD,
			imdb:     63350,
			tmdb:     10331,
			files: []file{
				{name: filmTitle + ".mkv", size: size, content: video},
				textFile(filmTitle+".fr.srt", bundledSubtitle),
				textFile("Codec.Setup.exe", "This is a harmless text file.\n"),
			},
		},
		{
			title:    episodeTitle,
			category: categoryTVHD,
			imdb:     55662,
			tmdb:     1930,
			tvdb:     71471,
			season:   1,
			episode:  1,
			files:    []file{{name: episodeTitle + ".mkv", size: size, content: video}},
		},
	}
}
