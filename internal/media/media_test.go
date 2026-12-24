package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareCreatesNothingBehindALink(t *testing.T) {
	for _, name := range []string{"downloads", "library"} {
		path, elsewhere := t.TempDir(), t.TempDir()
		if err := os.Symlink(elsewhere, filepath.Join(path, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := Prepare(path); err == nil {
			t.Errorf("accepts a link at %s", name)
		}
		if made, err := os.ReadDir(elsewhere); err != nil || len(made) > 0 {
			t.Errorf("%s: got %v, %v behind the link", name, made, err)
		}
	}
}
