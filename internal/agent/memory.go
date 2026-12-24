package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"sync"
	"time"

	"github.com/theoqueyroux/mazu/internal/files"
)

// maxWait is how long a check waits at most, in case the moment for it moves.
const maxWait = 24 * time.Hour

// memory is what outlives the agent.
type memory struct {
	path string

	mu    sync.Mutex
	saved struct {
		// Listening is set between up and down.
		Listening bool
		// Checks says when each service has to look for what it misses.
		Checks map[string]time.Time
	}
}

func (m *memory) load() error {
	content, err := os.ReadFile(m.path)
	if err == nil {
		err = json.Unmarshal(content, &m.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read %s: %w", m.path, err)
	}
	if m.saved.Checks == nil {
		m.saved.Checks = map[string]time.Time{}
	}
	return nil
}

func (m *memory) save() error {
	content, err := json.Marshal(m.saved)
	if err != nil {
		return err
	}
	return files.Write(m.path, content, 0o600)
}

func (m *memory) isListening() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saved.Listening
}

func (m *memory) setListening(listening bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.saved.Listening = listening
	return m.save()
}

// plan sets when to check service, or never if at is zero.
func (m *memory) plan(service string, at, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if at.IsZero() {
		delete(m.saved.Checks, service)
		return m.save()
	}
	if latest := now.Add(maxWait); at.After(latest) {
		at = latest
	}
	m.saved.Checks[service] = at.Round(0) // The clock of the machine, which also runs in its sleep.
	return m.save()
}

func (m *memory) checks() map[string]time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.saved.Checks)
}

// checkDue checks services whose time has come, even if the machine slept through it. Each has a
// next time before it starts, in case it fails.
func (a *Agent) checkDue(now time.Time) {
	for service, at := range a.memory.checks() {
		u, ok := a.units[service]
		if !ok || now.Before(at) || !a.mayListen(u.service) {
			continue
		}
		if err := a.memory.plan(service, now.Add(maxWait), now); err != nil {
			a.print("plan the next check of %s: %v", service, err)
			continue
		}
		a.check(service)
	}
}
