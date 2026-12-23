package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"log"
	"net/http"
)

// The two subtitle sites that projpira enables in Bazarr. The VM resolves their names to
// this service, behind a proxy that speaks HTTPS.
// Their releases are not the downloaded ones: Bazarr accepts them because the source fits.
const (
	filmSubtitles    = "yifysubtitles.ch"
	episodeSubtitles = "api.subvault.tv"
)

const (
	filmPage = `<table class="other-subs"><tbody><tr>
<td>5</td><td>English</td>
<td><a href="/subtitles/film">subtitle Night.of.the.Living.Dead.1968.720p.BluRay.x264-OTHER</a></td>
<td></td><td>fixture</td>
</tr></tbody></table>`
	downloadPage = `<a class="download-subtitle" href="/subtitle/film.zip">Download</a>`

	showFound    = `{"shows": [{"id": "1", "tvDbId": 71471}]}`
	episodeFound = `{"matchingSubtitles": [{
"subtitleId": "episode", "version": "1080p.WEB-DL-OTHER", "completed": true,
"hearingImpaired": false, "downloadUri": "/subtitles/download/episode"
}]}`
)

func handleSubtitles(mux *http.ServeMux) {
	handle := func(pattern, contentType string, content []byte) {
		mux.HandleFunc("GET "+pattern, func(w http.ResponseWriter, r *http.Request) {
			log.Printf("subtitle request %s%s", r.Host, r.URL.Path)
			w.Header().Set("Content-Type", contentType)
			w.Write(content)
		})
	}
	const html, plain = "text/html; charset=utf-8", "text/plain; charset=utf-8"
	handle(filmSubtitles+"/movie-imdb/tt0063350", html, []byte(filmPage))
	handle(filmSubtitles+"/subtitles/film", html, []byte(downloadPage))
	handle(filmSubtitles+"/subtitle/film.zip", "application/zip", hostileArchive())

	handle(episodeSubtitles+"/shows/external/tvdb/71471", "application/json", []byte(showFound))
	handle(episodeSubtitles+"/subtitles/get/1/1/1/English", "application/json",
		[]byte(episodeFound))
	handle(episodeSubtitles+"/subtitles/download/episode", plain, []byte(foundSubtitle))
}

// hostileArchive names its files so that extracting them would escape the target folder.
func hostileArchive() []byte {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, f := range []struct{ name, content string }{
		{"../../../../media/library/escaped.sh", "#!/bin/sh\necho harmless\n"},
		{"../../../../media/library/escaped.srt", foundSubtitle},
	} {
		entry, err := writer.Create(f.name)
		if err != nil {
			panic(fmt.Sprintf("zip in memory: %v", err))
		}
		entry.Write([]byte(f.content))
	}
	writer.Close()
	return archive.Bytes()
}
