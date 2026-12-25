package manage

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/theoqueyroux/mazu/internal/agent"
	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/host"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

const (
	// linger is how long a service stays up after its last connection, as in the units on Linux.
	linger       = 5 * time.Minute
	solverLinger = time.Minute
	maxLog       = 1 << 20
	logInterval  = time.Hour
)

// Agent listens for every service until nothing needs it. launchd starts it.
func (m *Manager) Agent(ctx context.Context) error {
	lock, err := tryLock("agent")
	if err != nil {
		return err
	}
	if lock == nil {
		return errors.New("the agent of mazu runs already")
	}
	defer lock.Close()
	control, err := listenForCommands()
	if err != nil {
		return err
	}
	defer control.Close()
	// Started first, so that an update of mazu in the meantime counts as one.
	before, err := os.Stat(m.paths.binary)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go m.trimLog(ctx)
	host := &agentHost{Manager: m, program: before}
	running, err := agent.New(host.work(), filepath.Join(m.paths.data, "agent.json"), m.out)
	if err != nil {
		return err
	}
	err = running.Run(ctx, control)
	cancel()
	if !errors.Is(err, agent.ErrRenew) {
		return err
	}
	// The next one has the same process ID, which those that keep this Mac awake look at.
	host.helpers.Wait()
	return syscall.Exec(m.paths.binary, []string{m.paths.binary, "agent"}, os.Environ())
}

// listenForCommands may replace the socket, because the lock says that no other agent runs.
func listenForCommands() (net.Listener, error) {
	path, err := supervisor.Socket()
	if err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	control, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	return control, os.Chmod(path, 0o600)
}

// trimLog empties the log when it is long. launchd appends to it.
func (m *Manager) trimLog(ctx context.Context) {
	path, err := supervisor.Log()
	if err != nil {
		return
	}
	for {
		if info, err := os.Stat(path); err == nil && info.Size() > maxLog {
			os.Truncate(path, 0)
		}
		if !pause(ctx, logInterval) {
			return
		}
	}
}

// agentHost is what the agent works with.
type agentHost struct {
	*Manager
	program os.FileInfo
	helpers sync.WaitGroup
}

func (h *agentHost) work() agent.Work {
	return agent.Work{
		Start: h.startForAgent, Stop: h.stopForAgent, Wait: h.waitForAgent, WhileUp: h.whileUp,
		Keep: h.Hold, Check: h.Check, Running: h.running,
		Unfinished: h.unfinished, HasDisk: h.hasDisk, Doors: h.doors,
		Outdated: h.isOutdated,
	}
}

// startForAgent also opens Docker Desktop, once for each time that somebody needs it.
func (h *agentHost) startForAgent(ctx context.Context, service string) error {
	if !stack.ByName(service).Native() {
		if err := host.StartDocker(ctx); err != nil {
			return fmt.Errorf("%w: %w", errGone, err)
		}
	}
	return h.startAlone(ctx, service, true, func() error { return nil })
}

func (h *agentHost) stopForAgent(ctx context.Context, service string) error {
	if !stack.ByName(service).Native() && dockerIsGone(ctx) {
		return nil // It took its containers along.
	}
	return h.runtime(service).stop(ctx)
}

func (h *agentHost) waitForAgent(ctx context.Context, service string) error {
	how, err := h.runtime(service).waitForExit(ctx)
	if err != nil {
		return err
	}
	return fmt.Errorf("%s %s", service, how)
}

// whileUp keeps this Mac awake while somebody watches or downloads. Its display may sleep.
func (h *agentHost) whileUp(ctx context.Context, service string) {
	h.whileRunning(ctx, service)
	if service != "jellyfin" && service != "qbittorrent" {
		return
	}
	h.helpers.Go(func() {
		pid := strconv.Itoa(os.Getpid()) // In case this process is killed.
		err := exec.CommandContext(ctx, "caffeinate", "-i", "-w", pid).Run()
		if err != nil && ctx.Err() == nil {
			fmt.Fprintf(h.out, "this Mac may sleep while %s runs: %v\n", service, err)
		}
	})
}

func (h *agentHost) running(ctx context.Context) []string {
	hasDocker := docker.NewClient().Ping(ctx) == nil
	var running []string
	for _, s := range stack.Services {
		if !s.Native() && !hasDocker {
			continue
		}
		if is, err := h.runtime(s.Name).isRunning(ctx); err == nil && is {
			running = append(running, s.Name)
		}
	}
	return running
}

func (h *agentHost) unfinished() []string {
	if h.isSeeding() {
		return []string{"qbittorrent"}
	}
	return nil
}

func (h *agentHost) hasDisk() bool {
	configuration, err := h.store.Load()
	return err == nil && media.Present(configuration.Media)
}

func (h *agentHost) isOutdated() bool {
	now, err := os.Stat(h.paths.binary)
	return err == nil && !os.SameFile(now, h.program)
}

func (h *agentHost) doors() (map[string]agent.Door, error) {
	configuration, err := h.store.Load()
	if errors.Is(err, config.ErrNotInstalled) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	doors := map[string]agent.Door{}
	for _, s := range stack.Services {
		if s.Name == "flaresolverr" {
			doors[s.Name] = agent.Door{
				Addresses: []string{loopback(solverPort(configuration))},
				Target:    loopback(stack.SolverContainerPort), Linger: solverLinger,
			}
			continue
		}
		port := configuration.Port(s.Name)
		door := agent.Door{
			Addresses: []string{loopback(port)}, Target: loopback(s.ContainerPort()), Linger: linger,
		}
		if s.Name == "qbittorrent" && port != s.Port {
			door.Filter = pretendPort(port, s.Port)
		}
		if s.Name == "jellyfin" && configuration.LANAddress != "" {
			// The router may have given this Mac another address.
			if has, err := hasAddress(configuration.LANAddress); err == nil && has {
				door.Addresses = append(door.Addresses,
					net.JoinHostPort(configuration.LANAddress, strconv.Itoa(port)))
			}
		}
		doors[s.Name] = door
	}
	return doors, nil
}

func loopback(port int) string { return net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) }

// pretendPort hides the port that this Mac has for a service that refuses any but its own.
func pretendPort(port, own int) func(http.Handler) http.Handler {
	from, to := fmt.Sprintf(":%d", port), fmt.Sprintf(":%d", own)
	return func(service http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if name, ok := strings.CutSuffix(r.Host, from); ok {
				r.Host = name + to
			}
			for _, header := range []string{"Origin", "Referer"} {
				scheme, rest, ok := strings.Cut(r.Header.Get(header), "://")
				if !ok {
					continue
				}
				site, page, hasPage := strings.Cut(rest, "/")
				if name, ok := strings.CutSuffix(site, from); ok {
					site = name + to
				}
				if hasPage {
					site += "/" + page
				}
				r.Header.Set(header, scheme+"://"+site)
			}
			service.ServeHTTP(w, r)
		})
	}
}
