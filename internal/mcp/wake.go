package mcp

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

const stateRunning = "running"

// linger keeps a service up between the calls of one conversation.
const linger = 5 * time.Minute

const handoverTimeout = time.Minute

// keeper lets services sleep some time after their last call, or when this process ends, but not
// before they are idle: a download from before may go on once they are awake.
type keeper struct {
	mu   sync.Mutex
	last map[string]lease
}

type lease struct {
	timer   *time.Timer
	release func() error
}

// letGo replaces the service's previous lease, so that each has one at most.
func (k *keeper) letGo(service string, release func() error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	previous, ok := k.last[service]
	if ok && previous.timer.Stop() {
		go previous.release()
	}
	k.last[service] = lease{
		time.AfterFunc(linger, func() { sleepWhenIdle(service, release) }), release,
	}
}

// close lets go of every service now.
func (k *keeper) close() {
	k.mu.Lock()
	defer k.mu.Unlock()
	for service, last := range k.last {
		if last.timer.Stop() {
			sleepWhenIdle(service, last.release)
		}
	}
}

func sleepWhenIdle(service string, release func() error) {
	ctx, cancel := context.WithTimeout(context.Background(), handoverTimeout)
	defer cancel()
	awake := stack.ByName(service)
	systemd.HandOver(ctx, awake.Unit(), awake.HoldUnit()) // If it fails, there is nobody to tell.
	release()
}

// wake starts a service, with those it needs, and keeps it up until done is called.
func (s *server) wake(ctx context.Context, service string) (done func(), err error) {
	if err := s.checkListening(ctx, service); err != nil {
		return nil, err
	}
	// The hold outlives the call, but ends with it as long as the service is not up.
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	keep := context.AfterFunc(ctx, cancel)
	release, err := systemd.Hold(lifetime, stack.ByName(service).Unit())
	if err != nil {
		cancel()
		return nil, problem(fmt.Sprintf("%s did not start; to see why, run on the server: "+
			"journalctl --user --since -5min", service))
	}
	keep()
	letGo := func() error {
		defer cancel()
		return release()
	}
	return func() { s.keeper.letGo(service, letGo) }, nil
}

// wakeEach wakes several services at once and keeps them up until done is called.
func (s *server) wakeEach(ctx context.Context, services ...string) (done func(), err error) {
	releases, failures := make([]func(), len(services)), make([]error, len(services))
	var group sync.WaitGroup
	for i, service := range services {
		group.Go(func() { releases[i], failures[i] = s.wake(ctx, service) })
	}
	group.Wait()
	done = func() {
		for _, release := range releases {
			if release != nil {
				release()
			}
		}
	}
	for _, failure := range failures {
		if failure != nil {
			done()
			return nil, failure
		}
	}
	return done, nil
}

// checkListening refuses to start what the user or a missing disk turned off.
func (s *server) checkListening(ctx context.Context, service string) error {
	if s.CheckMedia() != nil {
		return problem("the media disk is not mounted, so nothing can be downloaded; mount it " +
			"on the server, where `mazu status` shows the command")
	}
	awake := stack.ByName(service)
	units, err := systemd.Show(ctx, awake.Socket(), awake.Unit())
	if err != nil {
		return err
	}
	if units[0].ActiveState == "inactive" && units[1].ActiveState == "inactive" {
		return problem(service + " is turned off; run `mazu up` on the server")
	}
	return nil
}

// keepUntilImported hands the service to its hold unit, which outlives this process. It
// restarts the unit, because a running one may have just decided to stop.
// It has its own time limit, because starting the download may have used up all of ctx.
func keepUntilImported(ctx context.Context, service string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), handoverTimeout)
	defer cancel()
	return systemd.Run(ctx, "restart", stack.ByName(service).HoldUnit())
}
