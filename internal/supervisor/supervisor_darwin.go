package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/theoqueyroux/mazu/internal/host"
)

// LogCommand shows why a service did not start.
const LogCommand = "tail -n 50 ~/Library/Logs/mazu.log"

// DockerLogCommand shows what went wrong in the daemon.
const DockerLogCommand = "docker desktop logs"

// RelistenCutsOff says that Relisten ends every connection. The agent keeps them.
const RelistenCutsOff = false

const (
	dialRetry = 50 * time.Millisecond
	// renewTime is longer than one agent takes to hand over to the next.
	renewTime = 500 * time.Millisecond
)

// errAway means that no agent runs.
var errAway = errors.New("the agent of mazu does not run")

// dial waits for an agent that is about to listen until limit is over.
func dial(ctx context.Context, limit time.Duration) (net.Conn, error) {
	path, err := Socket()
	if err != nil {
		return nil, err
	}
	var dialer net.Dialer
	for deadline := time.Now().Add(limit); ; {
		connection, err := dialer.DialContext(ctx, "unix", path)
		if err == nil {
			return connection, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: %w", errAway, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(dialRetry):
		}
	}
}

// open sends a request and returns its answer, with the connection still open.
func open(ctx context.Context, limit time.Duration, request Request) (net.Conn, Answer, error) {
	var answer Answer
	connection, err := dial(ctx, limit)
	if err != nil {
		return nil, answer, err
	}
	forget := context.AfterFunc(ctx, func() { connection.Close() })
	defer forget()
	err = json.NewEncoder(connection).Encode(request)
	if err == nil {
		err = json.NewDecoder(connection).Decode(&answer)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if err != nil {
		err = fmt.Errorf("ask the agent of mazu: %w; to see why, run:\n  %s", err, LogCommand)
	} else if answer.Error != "" {
		err = errors.New(answer.Error)
	}
	if err != nil {
		return nil, answer, errors.Join(err, ignoreClosed(connection.Close()))
	}
	return connection, answer, nil
}

func ignoreClosed(err error) error {
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// do starts the agent if it does not run, and sends it a request.
func do(ctx context.Context, action Action, services ...string) error {
	return send(ctx, Request{Do: action, Services: services})
}

func send(ctx context.Context, request Request) error {
	if err := ensure(ctx); err != nil {
		return err
	}
	connection, _, err := open(ctx, renewTime, request)
	if err != nil {
		return err
	}
	return connection.Close()
}

// ask does not start an agent for a question: without one, every service is off.
func ask(ctx context.Context, services []string) (Answer, error) {
	connection, answer, err := open(ctx, renewTime, Request{Do: Ask, Services: services})
	if errors.Is(err, errAway) {
		answer = Answer{States: make([]State, len(services)), InUse: make([]bool, len(services))}
		for i := range services {
			answer.States[i] = Off
		}
		return answer, nil
	}
	if err != nil {
		return answer, err
	}
	return answer, connection.Close()
}

// Show returns the state of each service, in the order given, without waking any.
func Show(ctx context.Context, services ...string) ([]State, error) {
	answer, err := ask(ctx, services)
	return answer.States, err
}

// InUse tells whether a service has connections, or had some minutes ago.
func InUse(ctx context.Context, service string) (bool, error) {
	answer, err := ask(ctx, []string{service})
	return err == nil && answer.InUse[0], err
}

// ClearFailures does nothing: the agent starts whatever somebody asks for.
func ClearFailures(context.Context) error { return nil }

// Hold starts services, with those they need, and keeps them up until release is called or this
// process ends.
func Hold(ctx context.Context, services ...string) (release func() error, err error) {
	if err := ensure(ctx); err != nil {
		return nil, err
	}
	connection, _, err := open(ctx, renewTime, Request{Do: HoldThem, Services: services})
	if err != nil {
		return nil, fmt.Errorf("%w; to see why, run:\n  %s", err, LogCommand)
	}
	forget := context.AfterFunc(ctx, func() { connection.Close() })
	return func() error {
		forget()
		return ignoreClosed(connection.Close())
	}, nil
}

// HoldDocker makes sure that Docker Desktop runs. It stays up by itself.
func HoldDocker(ctx context.Context) (release func() error, err error) {
	return func() error { return nil }, host.StartDocker(ctx)
}

// HandOver lets a service sleep once it is idle. It does nothing if it was stopped meanwhile.
func HandOver(ctx context.Context, service string) error {
	states, err := Show(ctx, service)
	if err != nil || states[0] != Running {
		return err
	}
	return do(ctx, KeepThem, service)
}

// KeepWhileBusy starts a service if needed and lets it sleep once it is idle.
func KeepWhileBusy(ctx context.Context, service string) error { return do(ctx, KeepThem, service) }

// KeepAgain is KeepWhileBusy, also for work that began just now.
func KeepAgain(ctx context.Context, service string) error { return do(ctx, KeepThem, service) }

// Check makes a service look for what it misses. It does not wait.
func Check(ctx context.Context, service string) error { return do(ctx, CheckThem, service) }

// Schedule sets when to Check service next, or never if next is zero.
func Schedule(ctx context.Context, service string, next time.Time) error {
	return send(ctx, Request{Do: Plan, Services: []string{service}, At: next})
}

// Start starts a service, or takes it over if it runs already. The service stops if nothing needs
// it.
func Start(ctx context.Context, service string) error { return do(ctx, Settle, service) }

// Stop ends a service, whoever uses it.
func Stop(ctx context.Context, service string) error { return do(ctx, StopThem, service) }

// Up starts listening now and after every login. The agent finds out by itself whether the media
// disk is there.
func Up(ctx context.Context, _ bool) error { return do(ctx, Listen) }

// Down stops every service and stops listening, also after the next login.
func Down(ctx context.Context) error {
	installed, err := isInstalled()
	if err != nil || !installed {
		return err
	}
	return do(ctx, StopAll)
}

// StaleListener is never true: the agent listens where the installation says.
func StaleListener(context.Context, string) (bool, error) { return false, nil }

// Relisten listens where the installation says now, if the agent listens at all. With cutOff it
// also ends the connections through the addresses that are closed now.
func Relisten(ctx context.Context, _ string, cutOff bool) error {
	if cutOff {
		return do(ctx, CutOff)
	}
	return do(ctx, Reopen)
}
