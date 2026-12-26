package servarr

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The app hides the key in its answer, and gets it back like that.
func TestExpectOriginalKeepsWhatTheUserChose(t *testing.T) {
	const existing = `[
		{"id": 1, "fields": [{"name": "multiLanguages", "value": [2]}]},
		{"id": 2, "fields": [{"name": "apiKey", "value": "********"},
			{"name": "multiLanguages", "value": []}]},
		{"id": 3, "fields": [{"name": "baseUrl", "value": "no such setting"}]}
	]`
	var sent []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			io.WriteString(w, existing)
			return
		}
		body, _ := io.ReadAll(r.Body)
		sent = append(sent, r.URL.Path+" "+string(body))
	}))
	defer server.Close()
	if err := NewRadarr(server.URL, "key").ExpectOriginal(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := `/api/v3/indexer/2 {"fields":[{"name":"apiKey","value":"********"},` +
		`{"name":"multiLanguages","value":[-2]}],"id":2}`
	if len(sent) != 1 || strings.TrimSpace(sent[0]) != want {
		t.Errorf("sent %q", sent)
	}
}

func TestEnsureKeepsWhatTheUserChanged(t *testing.T) {
	const existing = `[
		{"id": 1, "implementation": "QBittorrent", "enable": true,
			"fields": [{"name": "host", "value": "elsewhere"}]},
		{"id": 2, "implementation": "QBittorrent", "enable": false, "priority": 7,
			"fields": [{"name": "host", "value": "qbittorrent"},
				{"name": "password", "value": "********"}, {"name": "useSsl", "value": true}]}
	]`
	var target, sent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			io.WriteString(w, existing)
			return
		}
		body, _ := io.ReadAll(r.Body)
		target, sent = r.Method+" "+r.URL.Path, string(body)
	}))
	defer server.Close()

	client := newApp(server.URL, "v3", "key")
	err := client.ensure(t.Context(), provider{
		path:           "/downloadclient",
		implementation: "QBittorrent",
		addressField:   "host",
		fields:         map[string]any{"host": "qbittorrent", "password": "new"},
		defaults:       map[string]any{"enable": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "PUT /api/v3/downloadclient/2"; target != want {
		t.Errorf("got %s, want %s", target, want)
	}
	var entry providerEntry
	if err := json.Unmarshal([]byte(sent), &entry); err != nil {
		t.Fatal(err)
	}
	if entry["enable"] != false || entry["priority"] != 7.0 ||
		entry.field("useSsl")["value"] != true || entry.field("password")["value"] != "new" {
		t.Errorf("sent %s", sent)
	}
}
