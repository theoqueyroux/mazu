package supervisor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theoqueyroux/mazu/internal/stack"
)

// A check that runs asks for its service again as it ends, which cancels the first stop and starts
// a socket. The systemctl here is a fake, so that no unit of whoever runs the test changes.
func TestDownStopsWhatAsksForItsServiceAgain(t *testing.T) {
	home, programs := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	units := filepath.Join(home, ".config/systemd/user")
	if err := os.MkdirAll(units, 0o700); err != nil {
		t.Fatal(err)
	}
	socket := stack.ByName("flaresolverr").Socket()
	for _, unit := range []string{stack.DockerUnit, socket} {
		if err := os.WriteFile(filepath.Join(units, unit), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(programs, "log")
	script := "#!/bin/sh\necho \"$2 $3 $4\" >>'" + log + "'\n" +
		"[ \"$2\" != stop ] || [ \"$(grep -c ^stop '" + log + "')\" -gt 1 ]\n"
	path := filepath.Join(programs, "systemctl")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", programs+":"+os.Getenv("PATH"))
	if err := Down(t.Context()); err != nil {
		t.Error(err)
	}
	calls, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	stop, disable := "stop "+stack.DockerUnit+" \n", "disable --now "+socket+"\n"
	if want := disable + stop + stop + disable; string(calls) != want {
		t.Errorf("got\n%swant\n%s", calls, strings.TrimSpace(want))
	}
}
