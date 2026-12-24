package manage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/stack"
)

// partialApp is the folder of a program that is not complete yet.
const partialApp = "partial"

// downloadPrograms fetches Jellyfin unless it is here.
func (m *Manager) downloadPrograms(ctx context.Context) error {
	n := native{m}
	version, _, err := n.wantedVersion()
	if err != nil {
		return err
	}
	if _, err := os.Stat(n.app(version)); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if version != stack.JellyfinVersion {
		return fmt.Errorf("the program of Jellyfin %s is missing, and this mazu has only %s; "+
			"install the newest mazu", version, stack.JellyfinVersion)
	}
	if err := n.fetchApp(ctx); err != nil {
		return fmt.Errorf("download Jellyfin: %w", err)
	}
	return nil
}

func (n native) fetchApp(ctx context.Context) error {
	if err := n.removePartial(ctx); err != nil {
		return err
	}
	partial := n.path("app", partialApp)
	mounted := filepath.Join(partial, "mounted")
	if err := os.MkdirAll(mounted, 0o700); err != nil {
		return err
	}
	// Whoever opens the folder can read who watched what.
	if err := os.Chmod(n.path(), 0o700); err != nil {
		return err
	}
	disk := filepath.Join(partial, "jellyfin.dmg")
	if err := download(ctx, stack.JellyfinURL, stack.JellyfinSum, disk); err != nil {
		return err
	}
	if err := command(ctx, "hdiutil", "attach", "-quiet", "-nobrowse", "-readonly", "-noautoopen",
		"-mountpoint", mounted, disk); err != nil {
		return err
	}
	ready := filepath.Join(partial, "ready")
	if err := os.Mkdir(ready, 0o700); err != nil {
		return err
	}
	err := command(ctx, "ditto",
		filepath.Join(mounted, "Jellyfin.app"), filepath.Join(ready, "Jellyfin.app"))
	if err == nil {
		err = files.Rename(ready, n.path("app", stack.JellyfinVersion))
	}
	return errors.Join(err, n.removePartial(context.WithoutCancel(ctx)))
}

// removePartial also unmounts the disk image, which an install that was killed leaves mounted.
func (n native) removePartial(ctx context.Context) error {
	partial := n.path("app", partialApp)
	if _, err := os.Stat(filepath.Join(partial, "mounted", "Jellyfin.app")); err == nil {
		err := command(ctx, "hdiutil", "detach", "-quiet", "-force", filepath.Join(partial, "mounted"))
		if err != nil {
			return err
		}
	}
	return os.RemoveAll(partial)
}

func command(ctx context.Context, name string, args ...string) error {
	output, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, output)
	}
	return nil
}

func download(ctx context.Context, url, sum, path string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, response.Status)
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(file, hash), response.Body); err != nil {
		return err
	}
	if found := hex.EncodeToString(hash.Sum(nil)); found != sum {
		return fmt.Errorf("%s has the checksum %s instead of %s", url, found, sum)
	}
	return nil
}

// replacePrograms moves Jellyfin to the version of this mazu, unless it is in use.
func (m *Manager) replacePrograms(ctx context.Context) error {
	n := native{m}
	wanted, installed, err := n.wantedVersion()
	if err != nil || !n.isSetUp() {
		return err // setUpJellyfin starts with the newest one.
	}
	if wanted == installed {
		return n.removeOldApps(wanted)
	}
	clients, err := m.clients()
	if err != nil {
		return err
	}
	err = m.whileStopped(ctx, clients, "jellyfin", func() error {
		return m.replace(ctx, stack.ByName("jellyfin"), func() error { return n.setVersion(wanted) })
	})
	if errors.Is(err, errBusy) {
		fmt.Fprintf(m.out, "jellyfin keeps its version: %v\n", err)
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(m.out, "jellyfin now runs %s\n", wanted)
	return n.removeOldApps(wanted)
}

// removeOldApps keeps the program that an unfinished update may go back to.
func (n native) removeOldApps(current string) error {
	if update, err := n.loadPending(); err != nil || update != nil {
		return err
	}
	apps, err := os.ReadDir(n.path("app"))
	if err != nil {
		return err
	}
	for _, app := range apps {
		if app.Name() != current && app.Name() != partialApp {
			if err := os.RemoveAll(n.path("app", app.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

// stopPrograms leaves nothing that runs from the folder of mazu or is mounted in it.
func (m *Manager) stopPrograms(ctx context.Context) error {
	n := native{m}
	return errors.Join(n.stop(ctx), n.removePartial(ctx))
}
