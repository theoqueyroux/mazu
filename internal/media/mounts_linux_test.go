package media

import (
	"os"
	"path/filepath"
	"slices"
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

// The kernel escapes spaces and tabs, but no other kind of space.
func TestMountPointsKeepUnusualSpaces(t *testing.T) {
	table := filepath.Join(t.TempDir(), "mountinfo")
	const line = "36 35 98:0 / /mnt/a\u00a0b\\040c rw - ext4 /dev/sdb1 rw\n"
	if err := os.WriteFile(table, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	points, err := mountPoints(table, 4)
	if want := []string{"/mnt/a\u00a0b c"}; err != nil || !slices.Equal(points, want) {
		t.Errorf("got %q, %v, want %q", points, err, want)
	}
}
