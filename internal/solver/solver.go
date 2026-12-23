// Package solver wakes FlareSolverr when Prowlarr needs it. FlareSolverr has no login, so nothing
// on the host may listen for it. Prowlarr's container has a relay on its own loopback instead,
// which asks a gate on the host through a Unix socket to start FlareSolverr and keep it up.
package solver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"
)

const (
	// Address is where Prowlarr finds the relay.
	Address = "127.0.0.1:8191"

	target = "flaresolverr:8191"
	wakeUp = "/run/pira/flaresolverr.sock"

	idleTime     = time.Minute
	startTimeout = 3 * time.Minute
	attempts     = 3
)

// Gate runs while somebody uses FlareSolverr, which systemd starts before it. It answers each
// connection with one byte, meaning that FlareSolverr is up, and returns a minute after the last.
func Gate(ctx context.Context) error {
	if os.Getenv("LISTEN_FDS") != "1" {
		return errors.New("only systemd can start the gate")
	}
	listener, err := net.FileListener(os.NewFile(3, "socket"))
	if err != nil {
		return err
	}
	opened, closed := make(chan net.Conn), make(chan struct{})
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			opened <- connection
		}
	}()
	users := 0
	idle := time.NewTimer(idleTime)
	for {
		select {
		case connection := <-opened:
			users++
			go func() {
				waitForEnd(connection)
				closed <- struct{}{}
			}()
		case <-closed:
			users--
			idle.Reset(idleTime)
		case <-idle.C:
			if users == 0 {
				return nil
			}
		case <-ctx.Done():
			return nil
		}
	}
}

func waitForEnd(connection net.Conn) {
	defer connection.Close()
	if _, err := connection.Write([]byte{1}); err == nil {
		io.Copy(io.Discard, connection)
	}
}

// Relay runs in Prowlarr's container and passes its connections on to FlareSolverr.
func Relay(ctx context.Context, log io.Writer) error {
	listener, err := net.Listen("tcp", Address)
	if err != nil {
		return err
	}
	context.AfterFunc(ctx, func() { listener.Close() })
	for {
		client, err := listener.Accept()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		go func() {
			defer client.Close()
			if err := forward(client); err != nil {
				fmt.Fprintf(log, "reach FlareSolverr: %v\n", err)
			}
		}()
	}
}

func forward(client net.Conn) error {
	gate, err := wake()
	if err != nil {
		return err
	}
	defer gate.Close()
	server, err := net.Dial("tcp", target)
	if err != nil {
		return err
	}
	defer server.Close()
	ended := make(chan struct{}, 2)
	for _, pair := range [][2]net.Conn{{client, server}, {server, client}} {
		go func() {
			io.Copy(pair[0], pair[1])
			ended <- struct{}{}
		}()
	}
	<-ended // Whoever ends first ends it for both.
	return nil
}

// wake returns once FlareSolverr is up, which it stays until the connection is closed. A gate that
// is about to stop drops the connection, and the next one starts it again.
func wake() (net.Conn, error) {
	var failures error
	for range attempts {
		gate, err := net.Dial("unix", wakeUp)
		if err != nil {
			return nil, err
		}
		err = gate.SetReadDeadline(time.Now().Add(startTimeout))
		if err == nil {
			_, err = gate.Read(make([]byte, 1))
		}
		if err == nil {
			return gate, nil
		}
		failures = errors.Join(err, gate.Close())
	}
	return nil, failures
}
