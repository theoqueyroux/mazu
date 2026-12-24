package manage

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/supervisor"
)

const (
	keptBackups = 3
	// partialBackup sorts after every finished one, which is named after its time.
	partialBackup = "partial"
	backupTime    = "20060102T150405Z"
	// configArchive holds the configuration volume; the files next to it are mazu's.
	configArchive   = "config.tar"
	configDirectory = "/config"
	// spareSpace is left free next to a backup, for what the new version writes.
	spareSpace = 200 << 20
)

// backUp copies the configuration of a stopped service and everything mazu knows to a
// new directory, which only the user can read.
func (m *Manager) backUp(ctx context.Context, service stack.Service) (string, error) {
	parent := filepath.Join(m.paths.backups(), service.Name)
	partial := filepath.Join(parent, partialBackup)
	if err := os.RemoveAll(partial); err != nil {
		return "", err
	}
	if err := os.MkdirAll(partial, 0o700); err != nil {
		return "", err
	}
	if err := m.fillBackup(ctx, service, partial); err != nil {
		return "", errors.Join(fmt.Errorf("back up %s: %w", service.Name, err),
			os.RemoveAll(partial))
	}
	backup := filepath.Join(parent, time.Now().UTC().Format(backupTime))
	if err := files.Rename(partial, backup); err != nil {
		return "", err
	}
	return backup, m.removeOldBackups(service.Name, backup)
}

func (m *Manager) fillBackup(ctx context.Context, service stack.Service, directory string) error {
	if service.Client != "" {
		return m.copyOwnFiles(directory) // It has no configuration.
	}
	// The volume is read through its container, which does not exist before the first start.
	if err := m.compose(ctx, nil, "create", service.Name); err != nil {
		return err
	}
	if err := checkSpace(ctx, service, directory); err != nil {
		return err
	}
	if err := m.copyOwnFiles(directory); err != nil {
		return err
	}
	return archiveConfig(ctx, service, filepath.Join(directory, configArchive))
}

func checkSpace(ctx context.Context, service stack.Service, directory string) error {
	size, err := docker.NewClient().VolumeSize(ctx, service.ConfigVolume())
	if err != nil {
		return err
	}
	var disk syscall.Statfs_t
	if err := syscall.Statfs(directory, &disk); err != nil {
		return fmt.Errorf("measure the free space of %s: %w", directory, err)
	}
	free := disk.Bavail * uint64(disk.Bsize)
	// The new version may rewrite its databases, which takes their size once more.
	needed := 2*size + spareSpace
	if free < needed {
		return fmt.Errorf("the disk of %s has %d MB free and needs %d MB; free some space",
			directory, free>>20, needed>>20)
	}
	return nil
}

// copyOwnFiles copies the settings, secrets and images, but not the earlier backups.
func (m *Manager) copyOwnFiles(directory string) error {
	return filepath.WalkDir(m.paths.data, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == m.paths.backups() {
			return filepath.SkipDir
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		name, err := filepath.Rel(m.paths.data, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return files.Write(filepath.Join(directory, name), content, 0o600)
	})
}

// archiveConfig goes through Docker because the files belong to subordinate user IDs.
func archiveConfig(ctx context.Context, service stack.Service, path string) error {
	archive, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer archive.Close()
	err = docker.NewClient().ReadArchive(ctx, containerName(service.Name), configDirectory, archive)
	if err != nil {
		return err
	}
	if err := checkComplete(archive); err != nil {
		return fmt.Errorf("copy from Docker: %w; to see why, run:\n"+
			"  %s", err, supervisor.DockerLogCommand)
	}
	return archive.Sync()
}

// checkComplete reads every entry and looks for the two empty blocks at the end, since Docker
// cannot report an error once it has begun to send an archive. It leaves archive at its start.
func checkComplete(archive *os.File) error {
	incomplete := errors.New("the archive is incomplete")
	end := make([]byte, 1024)
	if _, err := archive.Seek(-int64(len(end)), io.SeekEnd); err != nil {
		return errors.Join(incomplete, err)
	}
	if _, err := io.ReadFull(archive, end); err != nil {
		return err
	}
	if !bytes.Equal(end, make([]byte, len(end))) {
		return incomplete
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	entries := tar.NewReader(archive)
	for {
		_, err := entries.Next()
		if errors.Is(err, io.EOF) {
			_, err := archive.Seek(0, io.SeekStart)
			return err
		}
		if err != nil {
			return errors.Join(incomplete, err)
		}
	}
}

func containerName(service string) string { return stack.Project + "-" + service + "-1" }

// listBackups returns the finished backups of a service, oldest first.
func (m *Manager) listBackups(service string) ([]string, error) {
	backups, err := filepath.Glob(filepath.Join(m.paths.backups(), service, "[0-9]*Z"))
	slices.Sort(backups)
	return backups, err
}

// removeOldBackups keeps current whatever its time says, since the clock may have gone back.
func (m *Manager) removeOldBackups(service, current string) error {
	backups, err := m.listBackups(service)
	if err != nil {
		return err
	}
	backups = slices.DeleteFunc(backups, func(backup string) bool { return backup == current })
	for len(backups) >= keptBackups {
		if err := os.RemoveAll(backups[0]); err != nil {
			return err
		}
		backups = backups[1:]
	}
	return nil
}

// restore puts back the image and the configuration of a backup. It may run again after an
// interruption at any point.
func (m *Manager) restore(ctx context.Context, update pending) error {
	service := stack.ByName(update.Service)
	if service.Client != "" {
		if err := m.restoreImage(update); err != nil {
			return err
		}
		return m.clearPending()
	}
	// Opened and read before anything is deleted, in case the backup is gone or damaged.
	archive, err := os.Open(filepath.Join(update.Backup, configArchive))
	if err != nil {
		return err
	}
	defer archive.Close()
	if err := checkComplete(archive); err != nil {
		return fmt.Errorf("read the backup %s: %w", archive.Name(), err)
	}
	update.Restoring = true
	if err := m.savePending(update); err != nil {
		return err
	}
	if err := m.restoreImage(update); err != nil {
		return err
	}
	if err := m.recreateVolume(ctx, service); err != nil {
		return err
	}
	err = docker.NewClient().WriteArchive(
		ctx, containerName(service.Name), configDirectory, archive)
	if err != nil {
		return err
	}
	// Docker leaves the files in memory, where a power loss would take them.
	syscall.Sync()
	return m.clearPending()
}

func (m *Manager) restoreImage(update pending) error {
	images, err := loadImages(filepath.Join(update.Backup, "images.json"))
	if err != nil {
		return err
	}
	return m.setImage(update.Service, images[update.Service])
}

// recreateVolume empties the configuration, so that no file of the new version remains.
func (m *Manager) recreateVolume(ctx context.Context, service stack.Service) error {
	if err := m.compose(ctx, nil, "rm", "--stop", "--force", service.Name); err != nil {
		return err
	}
	if err := docker.NewClient().RemoveVolume(ctx, service.ConfigVolume()); err != nil {
		return err
	}
	return m.compose(ctx, nil, "create", service.Name)
}
