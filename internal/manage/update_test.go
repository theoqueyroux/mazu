package manage

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/image"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// FlareSolverr has no volume and both versions have one digest, so that only the Docker CLI is
// needed, which is a fake here: a test must never reach the daemon of whoever runs it.
func TestAFailedUpdateReturnsToTheOldVersion(t *testing.T) {
	const service = "flaresolverr"
	version := func(number int) image.Image {
		return image.Image{
			Repository: "example.org/" + service, Version: image.Version{number, 0},
			Digest: "sha256:" + strings.Repeat("0", 64),
		}
	}
	data, programs := t.TempDir(), t.TempDir()
	m := &Manager{out: io.Discard, paths: paths{data: data}}
	backup := filepath.Join(m.paths.backups(), service, "20260101T000000Z")
	content, err := stack.Images{service: version(1)}.File()
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Write(filepath.Join(backup, "images.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.setImage(service, version(2)); err != nil {
		t.Fatal(err)
	}
	update := pending{Service: service, Backup: backup}
	if err := m.savePending(update); err != nil {
		t.Fatal(err)
	}
	// It starts version 1 and no other, and notes that it did.
	started := filepath.Join(programs, "started")
	script := fmt.Sprintf("#!/bin/sh\ncase \" $* \" in\n"+
		"*\" up \"*) grep -q ':1.0@' '%s' && : >'%s' ;;\n*\" logs \"*) ;;\n*) exit 1 ;;\nesac\n",
		m.paths.images(), started)
	if err := os.WriteFile(filepath.Join(programs, "docker"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", programs+":"+os.Getenv("PATH"))

	err = m.prove(t.Context(), update)
	if err == nil || !strings.Contains(err.Error(), "the old version runs again") {
		t.Errorf("got error %v", err)
	}
	if _, err := os.Stat(started); err != nil {
		t.Errorf("the old version was not started: %v", err)
	}
	images, err := loadImages(m.paths.images())
	if err != nil || images[service].String() != version(1).String() {
		t.Errorf("got %v, %v, want version 1", images[service], err)
	}
	if left, err := m.loadPending(); left != nil || err != nil {
		t.Errorf("the update is still pending: %v, %v", left, err)
	}
}

func TestAnIncompleteBackupIsRefused(t *testing.T) {
	var whole bytes.Buffer
	archive := tar.NewWriter(&whole)
	database := append(make([]byte, 4095), 1)
	header := &tar.Header{Name: "database", Mode: 0o600, Size: int64(len(database))}
	if err := archive.WriteHeader(header); err != nil {
		t.Fatal(err)
	}
	if _, err := archive.Write(database); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	tests := map[string]struct {
		length   int
		complete bool
	}{
		"whole":             {whole.Len(), true},
		"empty":             {0, false},
		"cut inside a file": {2048, false}, // Ends in zeros, as a whole one does.
		"cut after a file":  {512 + len(database), false},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), configArchive)
			if err := os.WriteFile(path, whole.Bytes()[:test.length], 0o600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := checkComplete(file); (err == nil) != test.complete {
				t.Errorf("got %v, want complete %v", err, test.complete)
			}
		})
	}
}

func TestADamagedBackupDeletesNothing(t *testing.T) {
	data, programs := t.TempDir(), t.TempDir()
	m := &Manager{out: io.Discard, paths: paths{data: data}}
	backup := filepath.Join(m.paths.backups(), "sonarr", "20260101T000000Z")
	if err := files.Write(filepath.Join(backup, configArchive), []byte("cut"), 0o600); err != nil {
		t.Fatal(err)
	}
	called := filepath.Join(programs, "called")
	script := fmt.Sprintf("#!/bin/sh\n: >'%s'\nexit 1\n", called)
	if err := os.WriteFile(filepath.Join(programs, "docker"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", programs+":"+os.Getenv("PATH"))
	if err := m.restore(t.Context(), pending{Service: "sonarr", Backup: backup}); err == nil {
		t.Error("restored a damaged backup")
	}
	if _, err := os.Stat(called); err == nil {
		t.Error("changed containers before it read the backup")
	}
	if left, err := m.loadPending(); left != nil || err != nil {
		t.Errorf("marked the configuration as incomplete: %v, %v", left, err)
	}
}
