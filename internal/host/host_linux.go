// Package host checks what mazu needs from the machine and finds its programs.
package host

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/theoqueyroux/mazu/internal/docker"
	"github.com/theoqueyroux/mazu/internal/systemd"
)

const (
	firstSubordinateID = 100000
	minSubordinateIDs  = 65536
)

// Check reports every missing requirement at once, each with the command that fixes it.
func Check(ctx context.Context) error {
	account, err := user.Current()
	if err != nil {
		return fmt.Errorf("find the current user: %w", err)
	}
	if account.Uid == "0" {
		return errors.New("run mazu as your own user, not as root")
	}
	return errors.Join(
		checkCompose(ctx),
		checkSubordinateIDs(account, "/etc/subuid", "--add-subuids"),
		checkSubordinateIDs(account, "/etc/subgid", "--add-subgids"),
		checkLinger(account),
		checkRootlessDocker(ctx),
	)
}

func checkCompose(ctx context.Context) error {
	if err := exec.CommandContext(ctx, "docker", "compose", "version").Run(); err != nil {
		return errors.New("missing Docker Compose; install Docker with its Compose plugin:\n" +
			"  https://docs.docker.com/compose/install/linux/")
	}
	return nil
}

func checkSubordinateIDs(account *user.User, path, flag string) error {
	ranges, err := readSubordinateRanges(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	count, free := 0, firstSubordinateID
	for _, r := range ranges {
		if r.owner == account.Username || r.owner == account.Uid {
			count += r.count
		}
		free = max(free, r.first+r.count)
	}
	if count >= minSubordinateIDs {
		return nil
	}
	return fmt.Errorf("%s gives %s %d IDs and rootless Docker needs %d; run:\n"+
		"  sudo usermod %s %d-%d %s",
		path, account.Username, count, minSubordinateIDs,
		flag, free, free+minSubordinateIDs-1, account.Username)
}

type subordinateRange struct {
	owner        string
	first, count int
}

func readSubordinateRanges(path string) ([]subordinateRange, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var ranges []subordinateRange
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		owner, numbers, _ := strings.Cut(lines.Text(), ":")
		first, count, _ := strings.Cut(numbers, ":")
		r := subordinateRange{owner: owner}
		var errFirst, errCount error
		r.first, errFirst = strconv.Atoi(first)
		r.count, errCount = strconv.Atoi(count)
		if err := errors.Join(errFirst, errCount); err != nil {
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
		ranges = append(ranges, r)
	}
	return ranges, lines.Err()
}

func checkLinger(account *user.User) error {
	_, err := os.Stat(filepath.Join("/var/lib/systemd/linger", account.Username))
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("services would stop when you log out; run:\n"+
			"  sudo loginctl enable-linger %s", account.Username)
	}
	return err
}

func checkRootlessDocker(ctx context.Context) error {
	units, err := systemd.Show(ctx, "docker.service")
	if err != nil {
		return err
	}
	if units[0].LoadState != "loaded" {
		return errors.New("rootless Docker is not set up for your user; run:\n" +
			"  dockerd-rootless-setuptool.sh install --force\n" +
			"or on NixOS set `virtualisation.docker.rootless.enable = true;` and rebuild")
	}
	if err := systemd.Run(ctx, "start", "docker.service"); err != nil {
		return err
	}
	rootless, err := docker.NewClient().IsRootless(ctx)
	if err != nil {
		return err
	}
	if !rootless {
		return fmt.Errorf("the Docker daemon at %s is not rootless", docker.Socket())
	}
	return nil
}

// SocketProxy finds systemd-socket-proxyd, which lives outside PATH.
func SocketProxy() (string, error) {
	for _, directory := range []string{
		"/usr/lib/systemd",
		"/lib/systemd",
		"/run/current-system/systemd/lib/systemd",
	} {
		path := filepath.Join(directory, "systemd-socket-proxyd")
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	return "", errors.New("systemd-socket-proxyd is missing; " +
		"install your distribution's full systemd package")
}

// UseProgramFolders does nothing: the units name their programs, and shells know them.
func UseProgramFolders() error { return nil }
