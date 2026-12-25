// Package agent does on macOS what systemd does on Linux: it listens for every service, starts one
// with those it needs when something connects, keeps it up while anything uses it, then stops it.
// It knows nothing of macOS or of what a service runs in, which Work tells it.
package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

const (
	tick = 10 * time.Second
	// restTime is how long an agent that listens for nothing stays for the next command.
	restTime = time.Minute
)

// ErrGone means that what a service runs in was closed, so that starting it again would only
// reopen that against the will of the user.
var ErrGone = errors.New("what it runs in was closed")

// ErrRenew means that the program on the disk is another one, which should go on.
var ErrRenew = errors.New("the agent has a new version")

// Work is what the agent calls to act on services.
type Work struct {
	// Start returns once the service is up.
	Start func(ctx context.Context, service string) error
	Stop  func(ctx context.Context, service string) error
	// Wait blocks until the service ends by itself, and says how.
	Wait func(ctx context.Context, service string) error
	// WhileUp starts what the service needs for as long as it is up, which is when ctx ends.
	WhileUp func(ctx context.Context, service string)
	// Keep returns once the service is idle.
	Keep func(ctx context.Context, service string) error
	// Check makes the service look for what it misses.
	Check func(ctx context.Context, service string) error
	// Running lists the services that run already, such as from an earlier agent.
	Running func(ctx context.Context) []string
	// Unfinished lists the services with work that goes on after a restart of the machine.
	Unfinished func() []string
	// HasDisk reports whether the disk of the videos is there.
	HasDisk func() bool
	// Doors says where to listen for each service.
	Doors func() (map[string]Door, error)
	// Outdated reports whether the program on the disk is another one.
	Outdated func() bool
}

// Agent runs until its context ends.
type Agent struct {
	work   Work
	log    io.Writer
	memory memory
	units  map[string]*unit
	doors  map[string]*door

	ctx     context.Context
	control net.Listener
	leave   chan error

	mu       sync.Mutex
	keepers  map[string]*keeper
	checking map[string]bool
	hasDisk  bool
	clients  int // Connections to the control socket.
	lastUse  time.Time
}

// New returns an agent that remembers what it needs after a restart in the file at path.
func New(work Work, path string, log io.Writer) (*Agent, error) {
	a := &Agent{
		work: work, log: log, memory: memory{path: path}, leave: make(chan error, 1),
		units: map[string]*unit{}, doors: map[string]*door{},
		keepers: map[string]*keeper{}, checking: map[string]bool{},
	}
	for _, s := range stack.Services {
		a.units[s.Name] = &unit{agent: a, service: s, state: supervisor.Asleep}
		a.doors[s.Name] = &door{agent: a, unit: a.units[s.Name], open: map[string]*listener{}}
	}
	return a, a.memory.load()
}

// Run answers requests on control until ctx ends. It returns nil when nothing needs the agent any
// more, and ErrRenew when a new version should take over. The services that run stay up.
func (a *Agent) Run(ctx context.Context, control net.Listener) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	a.ctx, a.control, a.hasDisk, a.lastUse = ctx, control, a.work.HasDisk(), time.Now()
	defer control.Close()
	defer a.closeDoors(func(stack.Service) bool { return true })
	complaint := a.complain("", a.listen(false))
	go a.adopt()
	go a.serve(control)
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-a.leave:
			return err
		case <-ticker.C:
			a.lookAtDisk()
			complaint = a.complain(complaint, a.listen(false))
			a.checkDue(time.Now())
			if a.isUnneeded() {
				return nil
			}
			if a.mayRenew() {
				return ErrRenew
			}
		}
	}
}

func (a *Agent) print(format string, values ...any) {
	fmt.Fprintf(a.log, time.Now().Format(time.DateTime)+" "+format+"\n", values...)
}

// adopt lets go of what an earlier agent left running, once it is idle.
func (a *Agent) adopt() {
	for _, service := range a.work.Running(a.ctx) {
		if a.units[service].service.Client == "" {
			go a.keep(a.ctx, service)
			continue
		}
		go a.settle(a.ctx, service)
	}
	a.resume()
}

// resume starts what has to go on, unless mazu is turned off.
func (a *Agent) resume() {
	for _, service := range a.work.Unfinished() {
		if a.mayListen(a.units[service].service) {
			go a.keep(a.ctx, service)
		}
	}
}

// settle takes over a service that runs, which then stops if nothing needs it.
func (a *Agent) settle(ctx context.Context, service string) error {
	held, err := a.units[service].hold(ctx)
	if err == nil {
		held.release()
	}
	return err
}

// lookAtDisk stops what needs the disk when that is gone, and closes its doors until it is back.
func (a *Agent) lookAtDisk() {
	has := a.work.HasDisk()
	a.mu.Lock()
	changed := has != a.hasDisk
	a.hasDisk = has
	a.mu.Unlock()
	if !changed {
		return
	}
	if has {
		a.print("the disk of the videos is back")
		return
	}
	a.print("the disk of the videos is gone")
	needsDisk := func(s stack.Service) bool { return s.NeedsMedia }
	a.closeDoors(needsDisk)
	a.end(errors.New("the disk of the videos is gone"), needsDisk)
}

// mayListen reports whether anything may wake the service. One that is there for another service
// alone also listens while that is up, such as during an install.
func (a *Agent) mayListen(s stack.Service) bool {
	isCalled := s.Client != "" && a.units[s.Client].isUp()
	a.mu.Lock()
	defer a.mu.Unlock()
	return (isCalled || a.memory.isListening()) && (a.hasDisk || !s.NeedsMedia)
}

// listen opens and closes what changed. With cutOff it ends the connections of other machines.
func (a *Agent) listen(cutOff bool) error {
	wanted, err := a.work.Doors()
	if err != nil {
		return fmt.Errorf("find out where to listen: %w", err)
	}
	var failures []error
	for _, s := range stack.Services {
		spec, ok := wanted[s.Name]
		if !ok || !a.mayListen(s) {
			spec = Door{}
		}
		failures = append(failures, a.doors[s.Name].change(spec, cutOff))
	}
	return errors.Join(failures...)
}

func (a *Agent) closeDoors(which func(stack.Service) bool) {
	for _, s := range stack.Services {
		if which(s) {
			a.doors[s.Name].change(Door{}, false) // Closing cannot fail.
		}
	}
}

// end stops services, whoever holds them, and waits until they have stopped.
func (a *Agent) end(reason error, which func(stack.Service) bool) error {
	failures := make([]error, len(stack.Services))
	var group sync.WaitGroup
	for i, s := range stack.Services {
		if which(s) {
			group.Go(func() { failures[i] = a.units[s.Name].stop(reason) })
		}
	}
	group.Wait()
	return errors.Join(failures...)
}

// stopAll also stops listening, until listen is asked for again.
func (a *Agent) stopAll() error {
	if err := a.memory.setListening(false); err != nil {
		return err
	}
	all := func(stack.Service) bool { return true }
	a.closeDoors(all)
	return a.end(errors.New("mazu was turned off"), all)
}

func (a *Agent) isUnneeded() bool {
	if a.memory.isListening() || a.isInUse() {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Since(a.lastUse) > restTime
}

// isInUse reports whether leaving now would interrupt a command or a service.
func (a *Agent) isInUse() bool {
	for _, u := range a.units {
		if u.isUp() {
			return true
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.clients > 0
}

// mayRenew reports whether a new version can take over without cutting anyone off. The services
// that run stay up meanwhile, and the new agent adopts them.
func (a *Agent) mayRenew() bool {
	if !a.work.Outdated() || a.isConnected() {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.clients == 0
}

func (a *Agent) isConnected() bool {
	for _, d := range a.doors {
		if d.isConnected() {
			return true
		}
	}
	return false
}

// complain prints a problem unless it is the last one again, and returns it.
func (a *Agent) complain(last string, problem error) string {
	if problem == nil {
		return ""
	}
	if problem.Error() != last {
		a.print("%v", problem)
	}
	return problem.Error()
}
