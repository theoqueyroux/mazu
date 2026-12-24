package supervisor

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

// LogCommand shows why a service did not start.
const LogCommand = "journalctl --user --since -5min"

// DockerLogCommand shows what went wrong in the daemon.
const DockerLogCommand = "journalctl --user --unit docker.service"

// RelistenCutsOff says that Relisten ends every connection.
const RelistenCutsOff = true

const stopRetries = 10

// Show returns the state of each service, in the order given, without waking any.
func Show(ctx context.Context, services ...string) ([]State, error) {
	names := make([]string, 0, 2*len(services))
	for _, service := range services {
		s := stack.ByName(service)
		names = append(names, s.Socket(), s.Unit())
	}
	units, err := systemd.Show(ctx, names...)
	if err != nil {
		return nil, err
	}
	states := make([]State, len(services))
	for i := range services {
		states[i] = stateOf(units[2*i], units[2*i+1])
	}
	return states, nil
}

func stateOf(socket, service systemd.Unit) State {
	if socket.ActiveState == "failed" {
		return Failed
	}
	switch service.ActiveState {
	case "active":
		return Running
	case "activating":
		return Starting
	case "deactivating":
		return Stopping
	case "failed":
		return Failed
	case "inactive":
		if socket.ActiveState == "active" {
			return Asleep
		}
		return Off
	default:
		return Unknown
	}
}

// InUse tells whether a service has connections, or had some minutes ago. For FlareSolverr that is
// its gate, which runs exactly while it is in use.
func InUse(ctx context.Context, service string) (bool, error) {
	units, err := systemd.Show(ctx, stack.ByName(service).Proxy())
	if err != nil {
		return false, err
	}
	return units[0].ActiveState != "inactive" && units[0].ActiveState != "failed", nil
}

// ClearFailures also resets how often the units started lately, which systemd would refuse at some
// point.
func ClearFailures(ctx context.Context) error {
	return systemd.Run(ctx, "reset-failed", "mazu-*")
}

// Hold starts services, with those they need, and keeps them up until release is called or this
// process ends.
func Hold(ctx context.Context, services ...string) (release func() error, err error) {
	units := make([]string, len(services))
	for i, service := range services {
		units[i] = stack.ByName(service).Unit()
	}
	return systemd.Hold(ctx, units...)
}

// HoldDocker keeps the daemon running until release is called or this process ends.
func HoldDocker(ctx context.Context) (release func() error, err error) {
	// An interrupted install or uninstall can leave Docker's data without the units.
	holder := "docker.service"
	if hasUnit(stack.DockerUnit) {
		holder = stack.DockerUnit
	}
	release, err = systemd.Hold(ctx, holder)
	if err != nil {
		// A daemon that is about to stop can take the hold with it.
		release, err = systemd.Hold(ctx, holder)
	}
	return release, err
}

// HandOver lets a service sleep once it is idle. It does nothing if it was stopped meanwhile.
func HandOver(ctx context.Context, service string) error {
	s := stack.ByName(service)
	return systemd.HandOver(ctx, s.Unit(), s.HoldUnit())
}

// KeepWhileBusy starts a service if needed and lets it sleep once it is idle. It does not wait.
func KeepWhileBusy(ctx context.Context, service string) error {
	return systemd.Run(ctx, "start", "--no-block", stack.ByName(service).HoldUnit())
}

// KeepAgain is KeepWhileBusy for work that began just now: it restarts the hold unit, because a
// running one may have just decided to stop.
func KeepAgain(ctx context.Context, service string) error {
	return systemd.Run(ctx, "restart", stack.ByName(service).HoldUnit())
}

// Check makes a service look for what it misses. It does not wait.
func Check(ctx context.Context, service string) error {
	return systemd.Run(ctx, "start", "--no-block", checkUnit(service))
}

// Start starts a service, or takes over its container if that runs already. The service stops if
// nothing needs it.
func Start(ctx context.Context, service string) error {
	return systemd.Run(ctx, "start", stack.ByName(service).Unit())
}

// Stop ends a service, whoever uses it. It tries again when a new connection asks for the service.
func Stop(ctx context.Context, service string) error {
	return untilStopped(func() error { return stopUnits(ctx, stack.ByName(service)) })
}

// untilStopped repeats a stop that systemd canceled, because a start asked for the same units. A
// proxy and a check do so as they end, for the hold unit that OnSuccess= and OnFailure= name.
func untilStopped(stop func() error) error {
	err := stop()
	for range stopRetries {
		if err == nil {
			break
		}
		err = stop()
	}
	return err
}

// stopUnits ends the proxy first: as it ends it asks for the service again, which would
// cancel a stop of the service that waits for the proxy.
func stopUnits(ctx context.Context, service stack.Service) error {
	if err := systemd.Run(ctx, "stop", service.Proxy()); err != nil {
		return err
	}
	return systemd.Run(ctx, "stop", service.Unit())
}

// Up starts listening now and after every reboot. Without the media disk, systemd opens the
// sockets that need it once it is there.
func Up(ctx context.Context, media bool) error {
	units, err := wakers()
	if err != nil {
		return err
	}
	if err := systemd.Run(ctx, append([]string{"enable"}, units...)...); err != nil {
		return err
	}
	if !media {
		units = slices.DeleteFunc(units, isMediaSocket)
	}
	return systemd.Run(ctx, append([]string{"start"}, units...)...)
}

// Down stops every service and stops listening, also after a reboot.
func Down(ctx context.Context) error {
	if !hasUnit(stack.DockerUnit) {
		return nil // Nothing is installed that could run.
	}
	err := stopListening(ctx)
	err = errors.Join(err, untilStopped(func() error {
		return systemd.Run(ctx, "stop", stack.DockerUnit)
	}))
	// What asked for a service meanwhile started a socket again, and one that was about to sleep
	// may have made a timer.
	return errors.Join(err, stopListening(ctx))
}

func stopListening(ctx context.Context) error {
	units, err := wakers()
	if err != nil {
		return err
	}
	// An interrupted install wrote only some.
	units = slices.DeleteFunc(units, func(unit string) bool { return !hasUnit(unit) })
	if len(units) == 0 {
		return nil
	}
	return systemd.Run(ctx, append([]string{"disable", "--now"}, units...)...)
}

// wakers lists every unit that can wake a service, now or at boot.
func wakers() ([]string, error) {
	timers, err := timers()
	return slices.Concat([]string{stack.SettleUnit}, stack.Sockets(), timers), err
}

func isMediaSocket(unit string) bool {
	return slices.ContainsFunc(stack.Services, func(s stack.Service) bool {
		return s.NeedsMedia && s.Socket() == unit
	})
}

// StaleListener reports whether the socket has listened since before its file changed.
func StaleListener(ctx context.Context, service string) (bool, error) {
	socket := stack.ByName(service).Socket()
	units, err := systemd.Show(ctx, socket)
	if err != nil || units[0].ActiveState != "active" {
		return false, err
	}
	path, err := unitPath(socket)
	if err != nil {
		return false, err
	}
	file, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	// systemd rounds down to the second as well.
	changed := file.ModTime().Truncate(time.Second)
	return changed.After(units[0].ActiveSince), nil
}

// Relisten listens where the installation says now, if it listens at all. That ends every
// connection.
func Relisten(ctx context.Context, service string, _ bool) error {
	return systemd.Run(ctx, "try-restart", stack.ByName(service).Socket())
}
