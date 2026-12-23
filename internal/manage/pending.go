package manage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/theoqueyroux/projpira/internal/files"
)

// pending is an update that has not proved itself: its file exists from the moment the
// service has a backup until its container is healthy or the backup is back in place.
type pending struct {
	Service string
	// Backup is the directory of the backup to return to.
	Backup string
	// Restoring means that the configuration volume may be incomplete.
	Restoring bool
}

// loadPending returns nil when no update is unfinished.
func (m *Manager) loadPending() (*pending, error) {
	content, err := os.ReadFile(m.paths.pending())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var update pending
	if err := json.Unmarshal(content, &update); err != nil {
		return nil, fmt.Errorf("read %s: %w", m.paths.pending(), err)
	}
	return &update, nil
}

func (m *Manager) savePending(update pending) error {
	content, err := json.Marshal(update)
	if err != nil {
		return err
	}
	return files.Write(m.paths.pending(), content, 0o600)
}

func (m *Manager) clearPending() error { return files.Remove(m.paths.pending()) }

// checkRestored refuses to start a service on a configuration that is only partly there.
func (m *Manager) checkRestored(service string) error {
	update, err := m.loadPending()
	if err != nil || update == nil {
		return err
	}
	if update.Service == service && update.Restoring {
		return fmt.Errorf("the configuration of %s is only partly restored; "+
			"run `projpira update` to finish", service)
	}
	return nil
}

// confirm ends the update of a service that has just become healthy.
func (m *Manager) confirm(service string) error {
	update, err := m.loadPending()
	if err != nil || update == nil || update.Service != service {
		return err
	}
	return m.clearPending()
}
