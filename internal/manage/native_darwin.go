package manage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/image"
	"github.com/theoqueyroux/mazu/internal/media"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// native is Jellyfin, which runs as a program of the user. Whoever starts it can end without it.
// Its folder holds each version of the program in app, everything it writes in data, and the
// version that data belongs to.
type native struct{ *Manager }

const (
	healthInterval = 100 * time.Millisecond
	healthTimeout  = 3 * time.Minute
	// patientTimeout is like startTimeout.
	patientTimeout = 9 * time.Minute
	exitInterval   = time.Second
	// stopTimeout is what Docker gives a container.
	stopTimeout = 10 * time.Second
)

// sandbox gives Jellyfin about what its container has on Linux: the videos to read, no secrets of
// mazu, and only its own data to write among all of these. The last rule that fits counts.
const sandbox = `(version 1)
(allow default)
(deny file-write* (subpath (param "MEDIA")))
(deny file-read-data file-write* (subpath (param "MAZU")))
(allow file-read-data (subpath (param "OWN")))
(allow file-write* (subpath (param "DATA")))`

func (n native) path(names ...string) string {
	return filepath.Join(append([]string{n.paths.jellyfin()}, names...)...)
}

func (n native) app(version string) string { return n.path("app", version, "Jellyfin.app") }

// version is empty before the first start.
func (n native) version() (string, error) {
	content, err := os.ReadFile(n.path("version"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(content)), err
}

func (n native) setVersion(version string) error {
	return files.Write(n.path("version"), []byte(version+"\n"), 0o600)
}

func (n native) isSetUp() bool {
	settings, err := os.ReadFile(n.path("data/config/system.xml"))
	return err == nil &&
		strings.Contains(string(settings), "<IsStartupWizardCompleted>true<")
}

// start refuses an unfinished setup wizard, since whoever reaches that owns the server.
func (n native) start(ctx context.Context, patient bool) error {
	if !n.isSetUp() {
		return errors.New("jellyfin has no administrator yet; run `mazu install`")
	}
	return n.launch(ctx, patient)
}

// launch returns once Jellyfin is healthy. It leaves alone one that runs already.
func (n native) launch(ctx context.Context, patient bool) error {
	running, err := n.isRunning(ctx)
	if err != nil {
		return err
	}
	if !running {
		if err := n.spawn(ctx); err != nil {
			return fmt.Errorf("start Jellyfin: %w", err)
		}
	}
	timeout := healthTimeout
	if patient {
		timeout = patientTimeout
	}
	for deadline := time.Now().Add(timeout); !isHealthy(ctx); {
		running, err := n.isRunning(ctx)
		if err != nil {
			return err
		}
		if !running {
			logs, err := n.lastLogs(ctx)
			return errors.Join(fmt.Errorf("jellyfin ended as it started:\n%s", logs), err)
		}
		if time.Now().After(deadline) {
			return errors.New("jellyfin did not become ready in time")
		}
		if !pause(ctx, healthInterval) {
			return ctx.Err()
		}
	}
	return nil
}

// isHealthy reads the answer, because a placeholder answers too while Jellyfin starts.
func isHealthy(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address("jellyfin")+"/health", nil)
	if err != nil {
		return false
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(response.Body, 100))
	return err == nil && string(answer) == "Healthy"
}

// spawn starts Jellyfin in a process group of its own. It keeps the file called running open and
// locked for as long as it lives, whoever started it, and that file says which group it is.
func (n native) spawn(ctx context.Context) error {
	version, err := n.version()
	if err != nil {
		return err
	}
	configuration, err := n.store.Load()
	if err != nil {
		return err
	}
	running, err := n.lockRunning(ctx)
	if err != nil {
		return err
	}
	defer running.Close()
	if err := running.Truncate(0); err != nil {
		return err
	}
	// It only grows until the next start; Jellyfin has log files of its own.
	output, err := os.OpenFile(
		n.path("output.log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer output.Close()
	contents, data := filepath.Join(n.app(version), "Contents"), n.path("data")
	own := media.Resolve(n.path())
	// Not bound to ctx, which ends with this mazu.
	command := exec.Command("/bin/sh", "-c", `echo $$ >&3; exec "$@"`, "sh",
		"/usr/bin/sandbox-exec", "-p", sandbox,
		"-D", "MEDIA="+media.Resolve(configuration.Media), "-D", "MAZU="+filepath.Dir(own),
		"-D", "OWN="+own, "-D", "DATA="+filepath.Join(own, "data"),
		filepath.Join(contents, "MacOS/jellyfin"),
		"--datadir", data, "--configdir", filepath.Join(data, "config"),
		"--cachedir", filepath.Join(data, "cache"), "--logdir", filepath.Join(data, "log"),
		"--webdir", filepath.Join(contents, "Resources/jellyfin-web"),
		"--ffmpeg", filepath.Join(contents, "MacOS/ffmpeg"))
	command.Dir = data
	command.Env = []string{
		"HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.TempDir(), "PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"LANG=en_US.UTF-8",
	}
	command.Stdout, command.Stderr = output, output
	command.ExtraFiles = []*os.File{running}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait() // Without this, it stays as a zombie once it ends.
	return nil
}

// lockRunning tries for a moment, because isRunning takes the lock too.
func (n native) lockRunning(ctx context.Context) (*os.File, error) {
	file, err := os.OpenFile(n.path("running"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for range 20 {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EWOULDBLOCK) || !pause(ctx, lockInterval/2) {
			break
		}
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("lock %s: %w", file.Name(), err), file.Close())
	}
	return file, nil
}

func (n native) isRunning(context.Context) (bool, error) {
	file, err := os.Open(n.path("running"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer file.Close()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// stop also ends the conversions that Jellyfin started, which are in its group.
func (n native) stop(ctx context.Context) error {
	signal := syscall.SIGTERM
	for deadline := time.Now().Add(stopTimeout); ; {
		running, err := n.isRunning(ctx)
		if err != nil || !running {
			return err
		}
		if time.Now().After(deadline) {
			signal = syscall.SIGKILL
		}
		content, err := os.ReadFile(n.path("running"))
		if err != nil {
			return err
		}
		// Empty for the moment between the lock and the start. The group is still the one of
		// Jellyfin, since the lock is held by a process in it.
		group, err := strconv.Atoi(strings.TrimSpace(string(content)))
		if err == nil && group > 1 {
			err := syscall.Kill(-group, signal)
			if err != nil && !errors.Is(err, syscall.ESRCH) {
				return fmt.Errorf("stop Jellyfin: %w", err)
			}
		}
		if !pause(ctx, healthInterval) {
			return ctx.Err()
		}
	}
}

// isStale is never true: a new version only comes with replacePrograms, which stops the old one.
func (n native) isStale(context.Context) (bool, error) { return false, nil }

func (n native) waitForExit(ctx context.Context) (string, error) {
	for {
		running, err := n.isRunning(ctx)
		if err != nil || !running {
			return "ended on its own", err
		}
		if !pause(ctx, exitInterval) {
			return "", ctx.Err()
		}
	}
}

func (n native) lastLogs(context.Context) (string, error) {
	content, err := os.ReadFile(n.path("output.log"))
	lines := strings.Split(strings.TrimSpace(string(content)), "\n")
	return strings.Join(lines[max(0, len(lines)-15):], "\n"), err
}

// copyTree clones, which takes no space until one of the two changes, where the disk can.
func copyTree(ctx context.Context, from, to string) error {
	output, err := exec.CommandContext(ctx, "/bin/cp", "-cRp", from, to).CombinedOutput()
	if err != nil {
		return fmt.Errorf("copy %s: %w: %s", from, err, output)
	}
	return nil
}

func size(directory string) (total uint64, err error) {
	err = filepath.WalkDir(directory, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		info, err := entry.Info()
		if err == nil {
			total += uint64(info.Size())
		}
		return err
	})
	return total, err
}

// The names in a backup.
const (
	savedData    = "jellyfin-data"
	savedVersion = "jellyfin-version"
)

func (n native) backUp(ctx context.Context, directory string) error {
	version, err := n.version()
	if err != nil {
		return err
	}
	data := n.path("data")
	needed, err := size(data)
	if err != nil {
		return err
	}
	if err := checkSpace(needed, directory); err != nil {
		return err
	}
	if err := copyTree(ctx, data, filepath.Join(directory, savedData)); err != nil {
		return err
	}
	return files.Write(filepath.Join(directory, savedVersion), []byte(version), 0o600)
}

// restore needs the old program too, which stays until the new version has proved itself.
func (n native) restore(ctx context.Context, directory string, begin func() error) error {
	saved := filepath.Join(directory, savedData)
	version, err := os.ReadFile(filepath.Join(directory, savedVersion))
	if err != nil {
		return err
	}
	for _, path := range []string{
		filepath.Join(saved, "config/system.xml"), n.app(string(version)),
	} {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("read the backup: %w", err)
		}
	}
	if err := begin(); err != nil {
		return err
	}
	if err := n.stop(ctx); err != nil {
		return err
	}
	if err := os.RemoveAll(n.path("data")); err != nil {
		return err
	}
	if err := copyTree(ctx, saved, n.path("data")); err != nil {
		return err
	}
	if err := n.setVersion(string(version)); err != nil {
		return err
	}
	syscall.Sync()
	return nil
}

// wantedVersion is the one of this mazu, or the installed one if that is newer: databases only
// migrate forward.
func (n native) wantedVersion() (wanted, installed string, err error) {
	installed, err = n.version()
	if err != nil || installed == "" {
		return stack.JellyfinVersion, "", err
	}
	current, known := image.ParseVersion(installed)
	ours, _ := image.ParseVersion(stack.JellyfinVersion)
	if !known {
		return "", "", fmt.Errorf("%s has no version: %q", n.path("version"), installed)
	}
	if ours.Newer(current) {
		return stack.JellyfinVersion, installed, nil
	}
	return installed, installed, nil
}
