package systemd

import (
	"fmt"
	"net"
	"os"
	"time"
)

// NotifyReady tells the service manager that the calling unit has started.
func NotifyReady() error { return notify("READY=1") }

// NotifyWaiting gives the calling unit at least this much more time to start.
func NotifyWaiting(extension time.Duration) error {
	return notify(fmt.Sprintf("EXTEND_TIMEOUT_USEC=%d", extension.Microseconds()))
}

func notify(message string) error {
	address := net.UnixAddr{Name: os.Getenv("NOTIFY_SOCKET"), Net: "unixgram"}
	connection, err := net.DialUnix("unixgram", nil, &address)
	if err != nil {
		return fmt.Errorf("notify systemd: %w", err)
	}
	defer connection.Close()
	if _, err := connection.Write([]byte(message)); err != nil {
		return fmt.Errorf("notify systemd: %w", err)
	}
	return nil
}
