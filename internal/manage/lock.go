package manage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const (
	lockInterval = 100 * time.Millisecond
	// operationLock is held by the commands that change the installation.
	operationLock = "operation"
)

// tryLock returns nil when another process holds the lock. The kernel releases it when this
// process ends, however it ends.
func tryLock(name string) (*os.File, error) {
	path := fmt.Sprintf("/run/user/%d/projpira-%s.lock", os.Getuid(), name)
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, file.Close()
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("lock %s: %w", path, err), file.Close())
	}
	return file, nil
}

// lockOperation keeps two commands from changing the installation at once.
func lockOperation() (*os.File, error) {
	lock, err := tryLock(operationLock)
	if err == nil && lock == nil {
		err = errors.New("another projpira command is changing the services; " +
			"wait until it has finished")
	}
	return lock, err
}

// lockService waits until nothing else starts, stops or replaces the container of service,
// and calls waiting in the meantime.
func lockService(
	ctx context.Context, service string, waiting func() error,
) (*os.File, error) {
	for {
		lock, err := tryLock(service)
		if err != nil || lock != nil {
			return lock, err
		}
		if err := waiting(); err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockInterval):
		}
	}
}
