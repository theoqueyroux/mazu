package systemd

import (
	"fmt"
	"net"
	"os"
)

// NotifyReady tells the service manager that the calling unit has started.
func NotifyReady() error {
	address := net.UnixAddr{Name: os.Getenv("NOTIFY_SOCKET"), Net: "unixgram"}
	connection, err := net.DialUnix("unixgram", nil, &address)
	if err != nil {
		return fmt.Errorf("notify systemd: %w", err)
	}
	defer connection.Close()
	if _, err := connection.Write([]byte("READY=1")); err != nil {
		return fmt.Errorf("notify systemd: %w", err)
	}
	return nil
}
