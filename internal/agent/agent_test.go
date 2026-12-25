package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/theoqueyroux/mazu/internal/supervisor"
)

// machine stands in for what runs the services. A service answers each connection with its name.
type machine struct {
	mu      sync.Mutex
	started map[string]int
	servers map[string]net.Listener
	crashes map[string]chan error
	hasDisk bool
	locked  sync.Mutex // Held by an update.
}

func (m *machine) start(ctx context.Context, service string) error {
	m.locked.Lock()
	defer m.locked.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.servers[service] != nil {
		return nil
	}
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	m.started[service]++
	m.servers[service], m.crashes[service] = server, make(chan error, 1)
	go func() {
		for {
			connection, err := server.Accept()
			if err != nil {
				return
			}
			io.WriteString(connection, service)
			connection.Close()
		}
	}()
	return nil
}

func (m *machine) stop(_ context.Context, service string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.servers[service] != nil {
		m.servers[service].Close()
	}
	delete(m.servers, service)
	return nil
}

func (m *machine) running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.servers)
}

func (m *machine) starts(service string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.started[service]
}

func (m *machine) crash(service string, how error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.crashes[service] <- how
}

func freeAddress(t *testing.T) string {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("this did not happen: " + what)
		}
	}
}

func runAgent(t *testing.T) (
	m *machine, a *Agent, door string, ask func(supervisor.Request) net.Conn,
) {
	m = &machine{
		started: map[string]int{}, servers: map[string]net.Listener{},
		crashes: map[string]chan error{}, hasDisk: true,
	}
	door = freeAddress(t)
	directory := t.TempDir()
	a, err := New(Work{
		Start: m.start, Stop: m.stop,
		Wait: func(ctx context.Context, service string) error {
			m.mu.Lock()
			crash := m.crashes[service]
			m.mu.Unlock()
			select {
			case err := <-crash:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		},
		WhileUp:    func(context.Context, string) {},
		Keep:       func(context.Context, string) error { return nil },
		Check:      func(context.Context, string) error { return nil },
		Running:    func(context.Context) []string { return nil },
		Unfinished: func() []string { return nil },
		HasDisk: func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.hasDisk
		},
		Doors: func() (map[string]Door, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			target := ""
			if server := m.servers["radarr"]; server != nil {
				target = server.Addr().String()
			}
			return map[string]Door{"radarr": {
				Addresses: []string{door}, Target: target, Linger: 50 * time.Millisecond,
			}}, nil
		},
		Outdated: func() bool { return false },
	}, filepath.Join(directory, "agent.json"), t.Output())
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(directory, "socket")
	control, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Run(ctx, control) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return m, a, door, func(request supervisor.Request) net.Conn {
		t.Helper()
		connection, err := net.Dial("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		var answer supervisor.Answer
		if err := errors.Join(json.NewEncoder(connection).Encode(request),
			json.NewDecoder(connection).Decode(&answer)); err != nil || answer.Error != "" {
			t.Fatal(err, answer.Error)
		}
		return connection
	}
}

func TestAServiceRunsWhileSomethingHoldsIt(t *testing.T) {
	m, a, _, ask := runAgent(t)
	holder := ask(supervisor.Request{Do: supervisor.HoldThem, Services: []string{"radarr"}})
	if m.running() != 3 {
		t.Fatalf("%d services run, want Radarr and the two it needs", m.running())
	}

	// An update stops it, replaces it and lets go of the lock. Whoever held it still does.
	m.locked.Lock()
	ask(supervisor.Request{Do: supervisor.StopThem, Services: []string{"radarr"}}).Close()
	if m.starts("radarr") != 1 || a.units["radarr"].show(true) == supervisor.Running {
		t.Error("it did not wait for the update")
	}
	m.locked.Unlock()
	eventually(t, "it starts again after the update", func() bool {
		return a.units["radarr"].show(true) == supervisor.Running
	})

	m.crash("radarr", errors.New("crashed"))
	eventually(t, "it starts again after a crash", func() bool { return m.starts("radarr") == 3 })
	holder.Close()
	eventually(t, "all sleep once nobody holds them", func() bool { return m.running() == 0 })
}

func TestAConnectionWakesAServiceUntilItIsTurnedOff(t *testing.T) {
	m, a, address, ask := runAgent(t)
	ask(supervisor.Request{Do: supervisor.Listen}).Close()
	holder := ask(supervisor.Request{Do: supervisor.HoldThem, Services: []string{"radarr"}})
	defer holder.Close()
	ask(supervisor.Request{Do: supervisor.Listen}).Close() // The fake has a new address each time.
	read := func() string {
		connection, err := net.Dial("tcp", address)
		if err != nil {
			return "closed"
		}
		defer connection.Close()
		answer, _ := io.ReadAll(connection)
		return string(answer)
	}
	if answer := read(); answer != "radarr" {
		t.Errorf("got %q through the door", answer)
	}

	m.mu.Lock()
	m.hasDisk = false
	m.mu.Unlock()
	a.lookAtDisk()
	eventually(t, "nothing uses the disk any more", func() bool { return m.running() == 0 })
	if read() != "closed" {
		t.Error("it still listens without the disk")
	}

	m.mu.Lock()
	m.hasDisk = true
	m.mu.Unlock()
	ask(supervisor.Request{Do: supervisor.Listen}).Close()
	started := m.starts("radarr")
	read()
	eventually(t, "a connection wakes it", func() bool { return m.starts("radarr") > started })
	ask(supervisor.Request{Do: supervisor.StopAll}).Close()
	time.Sleep(200 * time.Millisecond) // Longer than the door lingers.
	if m.running() != 0 || read() != "closed" {
		t.Error("it runs or listens after it was turned off")
	}
}

func TestAServiceStaysDownWhenDockerIsClosed(t *testing.T) {
	m, a, _, ask := runAgent(t)
	defer ask(supervisor.Request{Do: supervisor.HoldThem, Services: []string{"prowlarr"}}).Close()
	m.crash("prowlarr", ErrGone)
	eventually(t, "it ends", func() bool { return !a.units["prowlarr"].isUp() })
	if m.starts("prowlarr") != 1 {
		t.Error("it started again")
	}
}
