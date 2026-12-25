package manage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/image"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

// startTimeout is for a patient start. A service that takes longer than the start period of its
// health check, such as to migrate its database, is only checked again five minutes later.
const startTimeout = 9 * time.Minute

const (
	// idleWait covers the first minute of Sonarr and Radarr, when they do not know yet
	// whether they have downloads to import.
	idleWait      = 90 * time.Second
	retryInterval = 5 * time.Second
)

// UpdateServices moves every idle service to its newest version. A service that does not start
// gets its old version and configuration back.
func (m *Manager) UpdateServices(ctx context.Context) error {
	_, lock, err := m.beginUpdate(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	return m.updateServices(ctx)
}

// beginUpdate makes sure that the services can be updated. The caller closes the lock.
func (m *Manager) beginUpdate(ctx context.Context) (config.Config, *os.File, error) {
	configuration, err := m.store.Load()
	if err != nil {
		return configuration, nil, err
	}
	if configuration.PreviousLogin != nil {
		return configuration, nil, errors.New("only some services have the new login, so mazu " +
			"cannot tell whether they are in use; run `mazu install` to finish that change first")
	}
	if err := media.CheckMounted(configuration.Media, configuration.MediaID); err != nil {
		return configuration, nil, err
	}
	lock, err := lockOperation()
	if err != nil {
		return configuration, nil, err
	}
	if err := m.undoInterrupted(ctx); err != nil {
		return configuration, nil, errors.Join(err, lock.Close())
	}
	return configuration, lock, nil
}

func (m *Manager) updateServices(ctx context.Context) error {
	installed, wanted, err := m.imageVersions()
	if err != nil {
		return err
	}
	raised := len(changedImages(installed, wanted)) > 0
	programErr := m.downloadPrograms(ctx)
	if programErr == nil {
		programErr = m.replacePrograms(ctx)
	}
	fmt.Fprintln(m.out, "Looking for new versions...")
	targets, lookupErr := m.newestImages(ctx)
	if len(targets) == 0 {
		if lookupErr == nil && programErr == nil {
			fmt.Fprintln(m.out, "Every service is up to date.")
		}
		return errors.Join(programErr, lookupErr)
	}
	skipped, err := m.replaceImages(ctx, targets)
	if raised && ctx.Err() == nil {
		// This mazu was made for these versions, which can have settings that the old ones lacked.
		err = errors.Join(err, m.connectAgain(ctx))
	}
	if skipped {
		err = errors.Join(err, errors.New("some services were in use and were not updated; "+
			"run `mazu update` again later"))
	}
	return errors.Join(programErr, lookupErr, err)
}

// connectAgain gives the services their settings again.
func (m *Manager) connectAgain(ctx context.Context) error {
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	return m.whileHoldingDocker(ctx, func() error {
		release, err := m.startServices(ctx, configuration)
		if err != nil {
			return err
		}
		return errors.Join(m.wire(ctx, configuration), release())
	})
}

// undoInterrupted returns to the backup when an earlier run ended before the new version
// proved itself, and no start of the service has proved it since.
func (m *Manager) undoInterrupted(ctx context.Context) error {
	update, err := m.loadPending()
	if err != nil || update == nil {
		return err
	}
	fmt.Fprintf(m.out, "Undoing the interrupted update of %s...\n", update.Service)
	clients, err := m.clients()
	if err != nil {
		return err
	}
	// Failed starts of the unproven version count against the next ones.
	if err := supervisor.ClearFailures(ctx); err != nil {
		return err
	}
	return m.whileHoldingDocker(ctx, func() error {
		err := m.whileStopped(ctx, clients, update.Service, func() error {
			return m.undo(context.WithoutCancel(ctx))
		})
		if errors.Is(err, errBusy) {
			return m.confirm(update.Service) // It works: it is in use already.
		}
		return err
	})
}

// undo reads the pending update again, since a start may have proved it before the lock.
func (m *Manager) undo(ctx context.Context) error {
	update, err := m.loadPending()
	if err != nil || update == nil {
		return err
	}
	images, err := loadImages(m.paths.images())
	if err != nil {
		return err
	}
	if err := m.restore(ctx, *update); err != nil {
		return err
	}
	return m.removeUnused(ctx, update.Service, images[update.Service])
}

// whileHoldingDocker keeps the daemon running until step ends, also when the user interrupts
// it, because undoing an update takes the daemon.
func (m *Manager) whileHoldingDocker(ctx context.Context, step func() error) error {
	ctx = context.WithoutCancel(ctx)
	release, err := supervisor.HoldDocker(ctx)
	if err != nil {
		return err
	}
	return errors.Join(step(), release())
}

// replaceImages downloads the images and then moves one service after the other to its own.
// It reports whether it left any as they were because they are in use.
func (m *Manager) replaceImages(
	ctx context.Context, targets stack.Images,
) (skipped bool, err error) {
	clients, err := m.clients()
	if err != nil {
		return false, err
	}
	err = m.whileHoldingDocker(ctx, func() error {
		downloaded, downloadErr := m.download(ctx, targets)
		busy, replaceErr := m.replaceWhenIdle(ctx, clients, downloaded)
		for _, service := range slices.Sorted(maps.Keys(busy)) {
			fmt.Fprintf(m.out, "%s keeps its version: %v\n", service, busy[service])
		}
		skipped = len(busy) > 0
		if ctx.Err() != nil {
			replaceErr = errors.Join(replaceErr, errors.New("interrupted; "+
				"run the same command again for the other services"))
		}
		return errors.Join(downloadErr, replaceErr,
			m.removeOldImages(context.WithoutCancel(ctx)))
	})
	return skipped, err
}

// replaceWhenIdle tries again for a while with the services that are in use. It returns
// those that stayed so, and why.
func (m *Manager) replaceWhenIdle(
	ctx context.Context, clients clients, targets stack.Images,
) (busy map[string]error, err error) {
	var failures []error
	for deadline := time.Now().Add(idleWait); ; {
		busy, err = m.replaceIdle(ctx, clients, targets)
		failures = append(failures, err)
		if len(busy) == 0 || time.Now().After(deadline) || !pause(ctx, retryInterval) {
			return busy, errors.Join(failures...)
		}
		maps.DeleteFunc(targets, func(service string, _ image.Image) bool {
			return busy[service] == nil
		})
	}
}

// replaceIdle returns the services that it left alone because they are in use, and why.
func (m *Manager) replaceIdle(
	ctx context.Context, clients clients, targets stack.Images,
) (busy map[string]error, err error) {
	busy = map[string]error{}
	var failures []error
	for _, s := range stack.Services {
		target, ok := targets[s.Name]
		if !ok || ctx.Err() != nil {
			continue
		}
		err := m.whileStopped(ctx, clients, s.Name, func() error {
			return m.replace(ctx, s, func() error { return m.setImage(s.Name, target) })
		})
		if errors.Is(err, errBusy) {
			busy[s.Name] = err
			continue
		}
		if err != nil {
			failures = append(failures, err)
			continue
		}
		fmt.Fprintf(m.out, "%s now runs %s, with a backup of its settings in %s\n", s.Name,
			target.Version, underHome(filepath.Join(m.paths.backups(), s.Name)))
	}
	return busy, errors.Join(failures...)
}

// pause returns false when ctx ends first.
func pause(ctx context.Context, duration time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(duration):
		return true
	}
}

// download fetches all images at once and returns those that arrived.
func (m *Manager) download(ctx context.Context, targets stack.Images) (stack.Images, error) {
	fmt.Fprintln(m.out, "Downloading new versions...")
	downloaded := stack.Images{}
	var mutex sync.Mutex
	var pulls []func() error
	for service, target := range targets {
		pulls = append(pulls, func() error {
			if _, err := m.docker(ctx, nil, "pull", "--quiet", target.String()); err != nil {
				return fmt.Errorf("%s was not updated: %w", service, err)
			}
			mutex.Lock()
			defer mutex.Unlock()
			downloaded[service] = target
			return nil
		})
	}
	err := parallel(pulls...)
	return downloaded, err
}

// replace backs up a stopped service, changes its version with set and starts it.
func (m *Manager) replace(ctx context.Context, service stack.Service, set func() error) error {
	unfinished, err := m.loadPending()
	if err != nil {
		return err
	}
	if unfinished != nil {
		// Its record is all that says which backup `mazu update` has to put back.
		return fmt.Errorf("%s was not updated, because %s first needs its backup; "+
			"run `mazu update` again", service.Name, unfinished.Service)
	}
	fmt.Fprintf(m.out, "Updating %s...\n", service.Name)
	backup, err := m.backUp(ctx, service)
	if err != nil {
		return err
	}
	update := pending{Service: service.Name, Backup: backup}
	if err := m.savePending(update); err != nil {
		return err
	}
	if err := set(); err != nil {
		return err
	}
	return m.prove(ctx, update)
}

// prove starts the container of an update and returns to the backup if that fails.
func (m *Manager) prove(ctx context.Context, update pending) error {
	service := update.Service
	startErr := m.start(ctx, service)
	if startErr == nil {
		return m.clearPending()
	}
	undo := context.WithoutCancel(ctx)
	if ctx.Err() != nil {
		startErr = errors.New("the update was interrupted")
	} else {
		startErr = errors.Join(startErr, m.lastLogs(undo, service))
	}
	images, err := loadImages(m.paths.images())
	if err != nil {
		return errors.Join(startErr, err)
	}
	failed := images[service]
	version := strings.TrimSpace(service + " " + failed.Version.String()) // Without one on macOS.
	if err := m.restore(undo, update); err != nil {
		return fmt.Errorf("%s did not start: %w\nand its backup in %s could not be put back; "+
			"run `mazu update` to try again: %w",
			version, startErr, update.Backup, err)
	}
	if err := m.start(undo, service); err != nil {
		return fmt.Errorf("%s did not start: %w\nIts old version and configuration are back "+
			"but do not start either; the backup is in %s: %w",
			version, startErr, update.Backup, err)
	}
	return errors.Join(
		fmt.Errorf("%s did not start; the old version runs again with its configuration: %w",
			version, startErr),
		// It equals the current configuration and would push out an older one.
		os.RemoveAll(update.Backup),
		m.removeUnused(undo, service, failed))
}

// removeUnused deletes the image of a failed update unless service runs it.
func (m *Manager) removeUnused(ctx context.Context, service string, failed image.Image) error {
	images, err := loadImages(m.paths.images())
	if err != nil {
		return err
	}
	if images[service].ByDigest() == failed.ByDigest() {
		return nil
	}
	return docker.NewClient().RemoveImage(ctx, failed.ByDigest())
}

func (m *Manager) start(ctx context.Context, service string) error {
	if err := m.checkMedia(service); err != nil {
		return err
	}
	return m.runtime(service).start(ctx, true)
}

// lastLogs returns the end of the container's log as an error, to print next to its cause.
func (m *Manager) lastLogs(ctx context.Context, service string) error {
	logs, err := m.runtime(service).lastLogs(ctx)
	if err != nil {
		return err
	}
	return fmt.Errorf("the last lines of its log:\n%s", strings.TrimSpace(logs))
}
