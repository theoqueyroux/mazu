package manage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/theoqueyroux/pira/internal/config"
	"github.com/theoqueyroux/pira/internal/docker"
	"github.com/theoqueyroux/pira/internal/files"
	"github.com/theoqueyroux/pira/internal/media"
	"github.com/theoqueyroux/pira/internal/stack"
	"github.com/theoqueyroux/pira/internal/systemd"
)

// Uninstall removes everything pira made and, only with videos, every download and video. The
// configuration goes last, so that a rerun can finish what an interruption left.
func (m *Manager) Uninstall(ctx context.Context, videos bool) error {
	lock, err := lockOperation()
	if err != nil {
		return err
	}
	defer lock.Close()
	configuration, err := m.store.Load()
	if err != nil {
		return err
	}
	if err := m.checkData(configuration); err != nil {
		return err
	}
	if err := m.confirmUninstall(ctx, configuration, videos); err != nil {
		return err
	}
	if err := m.forgetAccess(ctx); err != nil {
		return err
	}
	if err := m.removeServices(ctx); err != nil {
		return err
	}
	if videos {
		if err := media.EraseVideos(
			configuration.Media, configuration.MediaID, configuration.MediaLocation,
		); err != nil {
			return err
		}
	}
	if err := media.RemoveTraces(configuration.Media, configuration.MediaID); err != nil {
		fmt.Fprintf(m.out, "The files called .pira stay with your videos: %v\n", err)
	}
	// The answer and the services took time, in which something could be mounted there.
	if err := m.checkData(configuration); err != nil {
		return err
	}
	if err := os.RemoveAll(m.paths.data); err != nil {
		return err
	}
	_, err = fmt.Fprintln(m.out, "Removed.")
	return err
}

// checkData makes sure that deleting pira's own directory deletes nothing else.
func (m *Manager) checkData(configuration config.Config) error {
	return errors.Join(media.CheckOutside(configuration.Media, m.paths.data),
		media.CheckNoMounts(m.paths.data))
}

func (m *Manager) confirmUninstall(
	ctx context.Context, configuration config.Config, videos bool,
) error {
	fmt.Fprintln(m.out, "This stops every service now, also during playback or a download, and "+
		"deletes them\nwith their settings, accounts, indexers, history and backups.")
	expected := "yes"
	if videos {
		found, err := media.FindVideos(
			configuration.Media, configuration.MediaID, configuration.MediaLocation)
		if err != nil {
			return err
		}
		expected = "delete videos"
		fmt.Fprintf(m.out, "\nIt also deletes EVERY file in these directories, %d files with "+
			"%.1f GB:\n  %s\n", found.Files, float64(found.Bytes)/1e9,
			strings.Join(found.Directories, "\n  "))
	} else {
		fmt.Fprintf(m.out, "Your downloads and videos stay in %s.\n", configuration.Media)
	}
	question := fmt.Sprintf("\nThis cannot be undone. To go on, type %q: ", expected)
	answer, err := newPrompt(m.out).ask(ctx, question)
	if err != nil {
		return fmt.Errorf("nothing was removed: %w", err)
	}
	if answer != expected {
		return errors.New("nothing was removed")
	}
	return nil
}

func (m *Manager) removeServices(ctx context.Context) error {
	units, err := m.ownUnits()
	if err != nil {
		return err
	}
	// An interrupted install or uninstall can leave Docker's data without the units.
	holder := "docker.service"
	if slices.Contains(units, stack.DockerUnit) {
		holder = stack.DockerUnit
		if err := m.down(ctx); err != nil {
			return err
		}
	}
	if err := m.whileHolding(ctx, func() error {
		return m.removeDockerData(ctx)
	}, holder); err != nil {
		return err
	}
	// Its stop runs the binary, so that must not be gone yet.
	if holder == stack.DockerUnit {
		if err := systemd.Run(ctx, "stop", holder); err != nil {
			return err
		}
	}
	owned := []string{m.paths.mounts, m.paths.binary}
	for _, unit := range units {
		owned = append(owned, filepath.Join(m.paths.units, unit))
	}
	for _, service := range stack.Services {
		owned = append(owned, filepath.Join(m.paths.stamps, "stamp-"+checkTimer(service.Name)))
	}
	if err := files.Remove(owned...); err != nil {
		return err
	}
	return systemd.Run(ctx, "daemon-reload")
}

// ownUnits lists the units pira made that exist, and no other with a similar name.
func (m *Manager) ownUnits() ([]string, error) {
	units, err := stack.Units(stack.Host{})
	if err != nil {
		return nil, err
	}
	timers, err := m.timers()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.AppendSeq(timers, maps.Keys(units)), func(unit string) bool {
		return !m.hasUnit(unit)
	}), nil
}

// removeDockerData finds what Compose made by its label, which needs no Compose file.
func (m *Manager) removeDockerData(ctx context.Context) error {
	for _, kind := range []struct{ list, remove []string }{
		{[]string{"container", "ls", "--all"}, []string{"container", "rm", "--force"}},
		{[]string{"volume", "ls"}, []string{"volume", "rm"}},
		{[]string{"network", "ls"}, []string{"network", "rm"}},
	} {
		found, err := m.docker(ctx, nil,
			append(kind.list, "--quiet", "--filter", docker.ProjectFilter(stack.Project))...)
		if err != nil {
			return err
		}
		names := strings.Fields(found)
		if len(names) == 0 {
			continue
		}
		if _, err := m.docker(ctx, nil, append(kind.remove, names...)...); err != nil {
			return err
		}
	}
	return m.removeImages(ctx)
}

func (m *Manager) removeImages(ctx context.Context) error {
	if err := m.removeOldImages(ctx); err != nil {
		return err
	}
	installed, err := loadImages(m.paths.images())
	if err != nil {
		return err
	}
	for _, used := range installed {
		if err := docker.NewClient().RemoveImage(ctx, used.ByDigest()); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) hasUnit(unit string) bool {
	_, err := os.Lstat(filepath.Join(m.paths.units, unit))
	return !errors.Is(err, fs.ErrNotExist)
}
