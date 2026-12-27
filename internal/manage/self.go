package manage

import (
	"context"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/theoqueyroux/mazu/internal/config"
	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/host"
	"github.com/theoqueyroux/mazu/internal/releases"
	"github.com/theoqueyroux/mazu/internal/supervisor"
	"github.com/theoqueyroux/mazu/internal/terminal"
)

// The commands that one version of mazu runs of another. They have to stay as they are.
const (
	// SetUpCommand gets the lock of the operation as its first extra file.
	SetUpCommand    = "set-up-update"
	ServicesCommand = "update-services"
)

// The names in the folder of an update.
const (
	nextBinary     = "next"
	previousBinary = "previous"
	selfRecord     = "update.json"
)

// selfUpdate is an update of mazu itself that is not complete. Its file exists from the moment the
// new version may change the installation until that, or the previous version, has set it up. Two
// versions read it, so its fields keep their names.
type selfUpdate struct {
	From, To string
	// Off means that the user turned mazu off, which it stays.
	Off bool
	// Returning means that the new version failed and the previous one comes back.
	Returning bool
}

func (m *Manager) selfPath(name string) string { return filepath.Join(m.paths.self(), name) }

// loadSelfUpdate returns nil when no update is unfinished.
func (m *Manager) loadSelfUpdate() (*selfUpdate, error) {
	content, err := os.ReadFile(m.selfPath(selfRecord))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var update selfUpdate
	if err := json.Unmarshal(content, &update); err != nil {
		return nil, fmt.Errorf("read %s: %w", m.selfPath(selfRecord), err)
	}
	return &update, nil
}

func (m *Manager) saveSelfUpdate(update selfUpdate) error {
	content, err := json.Marshal(update)
	if err != nil {
		return err
	}
	return files.Write(m.selfPath(selfRecord), content, 0o600)
}

// clearSelfUpdate removes the record first, since the rest means nothing without it.
func (m *Manager) clearSelfUpdate() error {
	if err := files.Remove(m.selfPath(selfRecord)); err != nil {
		return err
	}
	return os.RemoveAll(m.paths.self())
}

// Update moves mazu to its newest release, or to the newest development version, and then has that
// one update the services.
func (m *Manager) Update(ctx context.Context, development bool) error {
	configuration, lock, err := m.beginUpdate(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	update, err := m.loadSelfUpdate()
	if err != nil {
		return err
	}
	var problem error
	if update == nil {
		update, problem = m.prepareUpdate(ctx, configuration, development)
		if problem != nil {
			problem = fmt.Errorf("mazu itself was not updated: %w", problem)
		}
	}
	if update == nil {
		// The services do not depend on this, such as when only GitHub does not answer.
		if ctx.Err() != nil {
			return problem
		}
		return errors.Join(m.updateServices(ctx), problem)
	}
	if err := m.finishUpdate(ctx, lock, *update); err != nil {
		return err
	}
	// The new version knows best how to update the services. This process ends here, and the lock
	// with it.
	return terminal.Exec(m.paths.binary, ServicesCommand)
}

// prepareUpdate downloads the new version and keeps what it takes to go back. It returns nil if
// there is nothing to do, and changes nothing that is in use.
func (m *Manager) prepareUpdate(
	ctx context.Context, configuration config.Config, development bool,
) (*selfUpdate, error) {
	to, binary, err := m.findUpdate(ctx, development)
	if err != nil || to == "" {
		return nil, err
	}
	// These would fail the set-up, of the previous version too.
	if err := host.Check(ctx); err != nil {
		return nil, err
	}
	if _, err := m.checkDisk(ctx, configuration, false); err != nil {
		return nil, err
	}
	fmt.Fprintln(m.out, "downloading mazu")
	if err := m.clearSelfUpdate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(m.paths.self(), 0o700); err != nil {
		return nil, err
	}
	update, err := m.fillUpdate(ctx, to, binary)
	if err != nil || update == nil {
		return nil, errors.Join(err, m.clearSelfUpdate())
	}
	return update, nil
}

// findUpdate returns the tag of the version to install, or "" if this one stays.
func (m *Manager) findUpdate(
	ctx context.Context, development bool,
) (tag string, binary releases.Binary, err error) {
	current := releases.Current()
	if development {
		binary, err = releases.Find(ctx, releases.Development)
		if err != nil {
			return "", binary, err
		}
		same, err := binary.Is(m.paths.binary)
		if err != nil {
			return "", binary, err
		}
		if same {
			fmt.Fprintf(m.out, "%s is the newest development version\n", releases.Name(current))
			return "", binary, nil
		}
		return releases.Development, binary, nil
	}
	latest, err := releases.Latest(ctx)
	if err != nil {
		return "", binary, err
	}
	if !releases.IsKnown(current) {
		return "", binary, fmt.Errorf("this one was built without a version, so mazu cannot tell "+
			"whether %s is newer; to install that, run the command of the README", releases.Name(latest))
	}
	if !releases.Newer(latest, current) {
		if releases.Newer(current, latest) {
			fmt.Fprintf(m.out, "%s is newer than the last release\n", releases.Name(current))
		} else {
			fmt.Fprintf(m.out, "%s is up to date\n", releases.Name(current))
		}
		return "", binary, nil
	}
	binary, err = releases.Find(ctx, latest)
	return latest, binary, err
}

// fillUpdate writes the folder of the update, and its record last. It returns nil for a development
// version that is older than this mazu.
func (m *Manager) fillUpdate(
	ctx context.Context, tag string, binary releases.Binary,
) (*selfUpdate, error) {
	next := m.selfPath(nextBinary)
	if err := binary.Download(ctx, next); err != nil {
		return nil, err
	}
	if err := os.Chmod(next, 0o755); err != nil {
		return nil, err
	}
	info, err := buildinfo.ReadFile(next)
	if err != nil {
		return nil, err
	}
	update := selfUpdate{From: releases.Current(), To: info.Main.Version}
	if tag != releases.Development && update.To != tag {
		return nil, fmt.Errorf("the release %s contains %s", tag, releases.Name(update.To))
	}
	if releases.Newer(update.From, update.To) {
		fmt.Fprintf(m.out, "%s stays, because %s is older\n",
			releases.Name(update.From), releases.Name(update.To))
		return nil, nil
	}
	states, err := supervisor.Show(ctx, "jellyfin")
	if err != nil {
		return nil, err
	}
	update.Off = states[0] == supervisor.Off
	for path, name := range m.returned() {
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if err := files.Write(m.selfPath(name), content, 0o600); err != nil {
			return nil, err
		}
	}
	if err := os.Chmod(m.selfPath(previousBinary), 0o755); err != nil {
		return nil, err
	}
	return &update, m.saveSelfUpdate(update)
}

// returned maps what comes back with the previous version to its name in the folder of the update.
// The new one may have dropped settings that the previous one needs, or added a service. It changes
// the version of none before it has proved itself.
func (m *Manager) returned() map[string]string {
	return map[string]string{
		m.paths.binary:   previousBinary,
		m.paths.images(): "images.json",
		filepath.Join(m.store.Directory, "config.json"): "config.json",
	}
}

// finishUpdate lets the new version set up the installation, and returns to the previous one if
// that fails. An interrupted update goes on here.
func (m *Manager) finishUpdate(ctx context.Context, lock *os.File, update selfUpdate) error {
	reason := "the update was interrupted"
	if !update.Returning {
		fmt.Fprintf(m.out, "updating %s to %s\n", releases.Name(update.From), releases.Name(update.To))
		err := m.runSetUp(ctx, lock, nextBinary, m.out)
		if left, err := m.loadSelfUpdate(); err != nil {
			return err
		} else if left == nil {
			fmt.Fprintf(m.out, "%s is installed\n\n", releases.Name(update.To))
			return nil
		}
		if _, ended := errors.AsType[*exec.ExitError](err); err != nil && !ended {
			reason = err.Error()
		} else if ctx.Err() == nil {
			reason = "it could not set up everything" // It said why.
		}
		update.Returning = true
		if err := m.saveSelfUpdate(update); err != nil {
			return err
		}
	}
	from, to := releases.Name(update.From), releases.Name(update.To)
	fmt.Fprintf(m.out, "returning to %s\n", from)
	// Whoever interrupts the update still wants a mazu that works.
	if err := m.returnToPrevious(context.WithoutCancel(ctx), lock); err != nil {
		return fmt.Errorf("%s was not installed: %s\n%s is back, but could not set up everything "+
			"either: %w\nrun `mazu update` to try again", to, reason, from, err)
	}
	return fmt.Errorf("%s was not installed: %s\n%s is back and works as before", to, reason, from)
}

func (m *Manager) returnToPrevious(ctx context.Context, lock *os.File) error {
	for path, name := range m.returned() {
		content, err := os.ReadFile(m.selfPath(name))
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o600)
		switch path {
		case m.paths.binary:
			mode = 0o755
		case m.paths.images():
			mode = 0o644
		}
		if err := files.Write(path, content, mode); err != nil {
			return err
		}
	}
	// What it prints on the way is what the user saw just now. Errors still show.
	return m.runSetUp(ctx, lock, previousBinary, io.Discard)
}

// runSetUp runs SetUpUpdate of the version in the folder of the update.
func (m *Manager) runSetUp(
	ctx context.Context, lock *os.File, binary string, out io.Writer,
) error {
	command := exec.CommandContext(ctx, m.selfPath(binary), SetUpCommand)
	command.Stdout, command.Stderr = out, os.Stderr
	// It keeps the lock if this process is killed.
	command.ExtraFiles = []*os.File{lock}
	// Out of reach of Ctrl+C, which must not end the return to the previous version. An update ends
	// through ctx, with time to clean up.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error { return command.Process.Signal(syscall.SIGTERM) }
	return command.Run()
}

// SetUpUpdate brings the installation to this version, for the mazu that runs it and has the lock.
func (m *Manager) SetUpUpdate(ctx context.Context) error {
	update, err := m.loadSelfUpdate()
	if err != nil {
		return err
	}
	if update == nil {
		return errors.New("only `mazu update` runs this")
	}
	const firstExtra = 3
	syscall.CloseOnExec(firstExtra) // What this starts must not keep the lock.
	lock := os.NewFile(firstExtra, operationLock)
	defer lock.Close()
	if err := host.Check(ctx); err != nil {
		return err
	}
	if err := m.setUp(ctx, InstallOptions{update: update}); err != nil {
		if ctx.Err() != nil {
			return errors.New("interrupted") // Whatever it cut off is no cause.
		}
		return err
	}
	return m.clearSelfUpdate()
}

const (
	// noticeTimeout is what `mazu status` may wait for GitHub, once in noticeInterval.
	noticeTimeout  = time.Second
	noticeInterval = 24 * time.Hour
)

// newerRelease returns the newest release if it is newer than this mazu, or "". It is only a
// notice, so a failure counts as none.
func (m *Manager) newerRelease(ctx context.Context) string {
	var heard struct {
		Asked   time.Time
		Version string
	}
	content, err := os.ReadFile(m.paths.latest())
	if err == nil {
		_ = json.Unmarshal(content, &heard) // A damaged file is as good as none.
	}
	if age := time.Since(heard.Asked); age < 0 || age > noticeInterval {
		ctx, cancel := context.WithTimeout(ctx, noticeTimeout)
		defer cancel()
		if latest, err := releases.Latest(ctx); err == nil {
			heard.Version = latest
		}
		// Also after a failure, or status would wait each time while the machine is offline.
		heard.Asked = time.Now()
		if content, err := json.Marshal(heard); err == nil {
			_ = files.Write(m.paths.latest(), content, 0o600)
		}
	}
	if !releases.Newer(heard.Version, releases.Current()) {
		return ""
	}
	return heard.Version
}
