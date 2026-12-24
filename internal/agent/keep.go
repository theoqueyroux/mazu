package agent

import (
	"context"
	"time"
)

const (
	keepPause    = 10 * time.Second
	checkTimeout = 30 * time.Minute
)

// keeper holds a service until it is idle.
type keeper struct {
	held  chan struct{} // Closed once the service is up, or err says why not.
	err   error
	again bool // Work began meanwhile, so it has to look once more.
}

// keep lets a service sleep once it is idle, and returns as soon as that holds it.
func (a *Agent) keep(ctx context.Context, service string) error {
	a.mu.Lock()
	k := a.keepers[service]
	if k == nil {
		k = &keeper{held: make(chan struct{})}
		a.keepers[service] = k
		go a.keepUntilIdle(k, service)
	}
	k.again = true
	a.mu.Unlock()
	select {
	case <-k.held:
		return k.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *Agent) keepUntilIdle(k *keeper, service string) {
	held, err := a.units[service].hold(a.ctx)
	if err != nil {
		a.print("keep %s: %v", service, err)
		a.mu.Lock()
		delete(a.keepers, service)
		k.err = err
		a.mu.Unlock()
		close(k.held)
		return
	}
	close(k.held)
	defer held.release()
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	go func() {
		select {
		case <-held.ended:
			cancel()
		case <-ctx.Done():
		}
	}()
	for a.mustLook(k, service, ctx.Err() != nil) {
		for {
			err := a.work.Keep(ctx, service)
			if err == nil || ctx.Err() != nil {
				break
			}
			a.print("keep %s running: %v", service, err)
			select {
			case <-ctx.Done():
			case <-time.After(keepPause):
			}
		}
	}
}

// mustLook reports whether work may have begun since the last look. Otherwise the keeper is done.
func (a *Agent) mustLook(k *keeper, service string, ended bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if k.again && !ended {
		k.again = false
		return true
	}
	delete(a.keepers, service)
	return false
}

// check makes a service look for what it misses. It does not wait.
func (a *Agent) check(service string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.checking[service] {
		return
	}
	a.checking[service] = true
	go func() {
		if err := a.checkNow(service); err != nil && a.ctx.Err() == nil {
			a.print("check %s: %v", service, err)
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.checking, service)
	}()
}

func (a *Agent) checkNow(service string) error {
	ctx, cancel := context.WithTimeout(a.ctx, checkTimeout)
	defer cancel()
	held, err := a.units[service].hold(ctx)
	if err != nil {
		return err
	}
	defer held.release()
	err = a.work.Check(ctx, service)
	if !held.hasEnded() {
		a.keep(a.ctx, service) // Also after a failure. It prints its own problems.
	}
	return err
}
