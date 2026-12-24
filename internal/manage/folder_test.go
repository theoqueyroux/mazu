package manage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestCompleteFolder(t *testing.T) {
	root := t.TempDir() + "/"
	for _, name := range []string{"Media One", "Media Two", "Séries", ".hidden"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "Sample.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	both := []string{"Media One", "Media Two"}
	for _, test := range []struct {
		typed, completed string
		names            []string
	}{
		{"M", "Media ", both},
		{"Media ", "Media ", both},
		{"Media T", "Media Two/", both[1:]},
		{"S", "Séries/", []string{"Séries"}},
		{"missing/x", "missing/x", nil},
	} {
		completed, names := completeFolder(root + test.typed)
		if completed != root+test.completed || !slices.Equal(names, test.names) {
			t.Errorf("%q gives %q and %q", test.typed, completed, names)
		}
	}
}
