package agent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

const (
	// A service that fails this often within failureTime stays down until something asks for it.
	maxFailures  = 5
	failureTime  = time.Minute
	restartPause = 2 * time.Second
)

// unit is one service. It runs from the first hold until the last one is released.
type unit struct {
	agent   *Agent
	service stack.Service

	mu      sync.Mutex
	state   supervisor.State // Of current, or how the last one ended: Asleep or Failed.
	current *run             // nil while nobody holds the service.
}

// run is the time between the first hold and the last release. The service can start several times
// in it, after a crash or because an update stopped it.
type run struct {
	holders int
	up      bool
	ready   chan struct{} // Closed while the service is up, and new for each start.
	changed chan struct{} // Gets a value when the number of holders falls.
	// cancel ends the current start of the service, and the time that it is up.
	cancel context.CancelFunc
	// over is why the run has to end although somebody holds it.
	over    error
	stopped []chan error // Each waits for the next stop.
	ended   chan struct{}
	err     error // Why it ended, once it has.
}

// hold keeps a service up until it is released. The service can still end before that.
type hold struct {
	release func()
	ended   <-chan struct{}
}

// hasEnded reports whether the service was stopped for good, so that nothing may start it again on
// behalf of this hold.
func (h hold) hasEnded() bool {
	select {
	case <-h.ended:
		return true
	default:
		return false
	}
}

// hold starts the service if it is down and returns once it is up.
func (u *unit) hold(ctx context.Context) (hold, error) {
	u.mu.Lock()
	r := u.current
	if r == nil {
		r = &run{
			ready: make(chan struct{}), changed: make(chan struct{}, 1),
			ended: make(chan struct{}), cancel: func() {},
		}
		u.current, u.state = r, supervisor.Starting
		go u.live(r)
	}
	r.holders++
	ready := r.ready
	u.mu.Unlock()
	held := hold{ended: r.ended, release: sync.OnceFunc(func() {
		u.mu.Lock()
		r.holders--
		u.mu.Unlock()
		select {
		case r.changed <- struct{}{}:
		default:
		}
	})}
	select {
	case <-ready:
		return held, nil
	case <-r.ended:
		held.release()
		return hold{}, r.err
	case <-ctx.Done():
		held.release()
		return hold{}, ctx.Err()
	}
}

// live starts the service again as long as somebody holds it.
func (u *unit) live(r *run) {
	a := u.agent
	var failures []time.Time
	for {
		ctx, cancel := context.WithCancel(a.ctx)
		u.mu.Lock()
		r.cancel = cancel
		if r.over != nil || len(r.stopped) > 0 {
			cancel() // Asked for before there was anything to cancel.
		}
		u.mu.Unlock()
		release, err := u.start(ctx, r)
		if err == nil {
			err = u.stay(ctx, r)
		}
		asked := ctx.Err() != nil
		cancel()
		if a.ctx.Err() != nil {
			return // The next agent adopts the service.
		}
		if asked {
			err = nil
		}
		u.leave(r)
		stopErr := a.work.Stop(a.ctx, u.service.Name)
		release()
		if err != nil {
			a.print("%s: %v", u.service.Name, err)
			failures = slices.DeleteFunc(append(failures, time.Now()), func(t time.Time) bool {
				return time.Since(t) > failureTime
			})
		}
		if u.finish(r, errors.Join(err, stopErr), stopErr, len(failures) >= maxFailures) {
			return
		}
		if err != nil {
			select {
			case <-a.ctx.Done():
				return
			case <-time.After(restartPause):
			}
		}
	}
}

// start brings up the service and those it needs, which stay up until release is called. It goes on
// without one of them that fails, because the service may work in part.
func (u *unit) start(ctx context.Context, r *run) (release func(), err error) {
	holds := make([]hold, len(u.service.Needs))
	first, others := sync.WaitGroup{}, sync.WaitGroup{}
	for i, need := range u.service.Needs {
		group := &first
		if !u.service.StartsAfter(need) {
			group = &others
		}
		group.Go(func() {
			held, err := u.agent.units[need].hold(ctx)
			if err != nil && ctx.Err() == nil {
				u.agent.print("%s goes on without %s: %v", u.service.Name, need, err)
			}
			holds[i] = held
		})
	}
	first.Wait()
	err = u.agent.work.Start(ctx, u.service.Name)
	others.Wait()
	release = func() {
		for _, held := range holds {
			if held.release != nil {
				held.release()
			}
		}
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return release, err
	}
	if len(u.service.Solvers()) > 0 {
		if err := u.agent.listen(false); err != nil {
			u.agent.print("%v", err)
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state, r.up = supervisor.Running, true
	close(r.ready)
	return release, nil
}

// stay returns when nobody holds the service any more, when it has to stop or, with an error, when
// it ended by itself.
func (u *unit) stay(ctx context.Context, r *run) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	exit := make(chan error, 1)
	go func() { exit <- u.agent.work.Wait(ctx, u.service.Name) }()
	u.agent.work.WhileUp(ctx, u.service.Name)
	for {
		u.mu.Lock()
		unused := r.holders == 0
		u.mu.Unlock()
		if unused {
			return nil
		}
		select {
		case <-r.changed:
		case <-ctx.Done():
			return nil
		case err := <-exit:
			return err
		}
	}
}

// leave makes those who ask for the service from now on wait for its next start.
func (u *unit) leave(r *run) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state = supervisor.Stopping
	if r.up {
		r.up, r.ready = false, make(chan struct{})
	}
}

// finish ends the run, unless somebody holds the service and it may start again.
func (u *unit) finish(r *run, err, stopErr error, tooOften bool) (ended bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, waiting := range r.stopped {
		waiting <- stopErr
	}
	r.stopped = nil
	gone := errors.Is(err, ErrGone)
	if r.holders > 0 && r.over == nil && !tooOften && !gone {
		u.state = supervisor.Starting
		return false
	}
	u.current, u.state = nil, supervisor.Asleep
	if err != nil && r.over == nil && !gone {
		u.state = supervisor.Failed
	}
	r.err = errors.Join(r.over, err)
	close(r.ended)
	return true
}

// stop returns once the service has stopped. If anybody holds it, it starts again, for which
// whoever replaces it makes it wait. With a reason it stays down.
func (u *unit) stop(reason error) error {
	u.mu.Lock()
	r := u.current
	if r == nil {
		u.mu.Unlock()
		return nil
	}
	waiting := make(chan error, 1)
	r.stopped = append(r.stopped, waiting)
	r.over = errors.Join(r.over, reason)
	r.cancel()
	u.mu.Unlock()
	select {
	case err := <-waiting:
		return err
	case <-u.agent.ctx.Done():
		return u.agent.ctx.Err()
	}
}

func (u *unit) isUp() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.current != nil
}

// show returns the state of the service, given whether its door is open.
func (u *unit) show(isListening bool) supervisor.State {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.current != nil || u.state == supervisor.Failed {
		return u.state
	}
	if isListening {
		return supervisor.Asleep
	}
	return supervisor.Off
}
