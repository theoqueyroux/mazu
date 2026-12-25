package servarr

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theoqueyroux/mazu/internal/api"
)

// Prowlarr repeats what the user typed, which must not reach the terminal.
func TestRefusedIndexerHidesTheAccount(t *testing.T) {
	const cookie = "typed-cookie"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprintf(w, `[%s
			{"propertyName": "Cookie", "errorMessage": "Bad cookie %s", "attemptedValue": "%s"},
			{"propertyName": "UserAgent", "errorMessage": "'User Agent' must not be empty."}]`,
			strings.Repeat(" ", 1000), cookie, cookie)
	}))
	defer server.Close()
	field := func(name, label string) any {
		return map[string]any{"name": name, "label": label, "type": "textbox"}
	}
	site := Indexer{Privacy: "private", entry: providerEntry{
		"fields": []any{field("cookie", "Cookie"), field("userAgent", "Cookie User-Agent")},
	}}
	err := (&Prowlarr{app{api.Client{BaseURL: server.URL}}}).TestIndexer(t.Context(), site)
	refused, ok := errors.AsType[*RefusedError](err)
	if !ok || len(refused.Missing) != 1 || refused.Missing[0] != "Cookie User-Agent" {
		t.Fatalf("got %#v", err)
	}
	if text := fmt.Sprintf("%v %+v", err, refused.Unwrap()); strings.Contains(text, cookie) {
		t.Errorf("the error shows the cookie: %s", text)
	}
}
