package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"sync"
	"time"
)

// Door is where the agent listens for a service. The zero value is closed.
type Door struct {
	// Addresses has the loopback one first.
	Addresses []string
	// Target is where the service itself listens.
	Target string
	// Filter sees each request before the service does. Without one, the door passes on bytes.
	Filter func(service http.Handler) http.Handler
	// Linger is how long the service stays up after the last connection.
	Linger time.Duration
}

type door struct {
	agent *Agent
	unit  *unit

	mu        sync.Mutex
	spec      Door
	open      map[string]*listener
	problem   error // Why the loopback address is closed.
	connected int
	users     int // Those connected, and those who were lately.
}

// listener is one open address, with the connections that came through it.
type listener struct {
	net.Listener
	mu          sync.Mutex
	connections map[net.Conn]bool
}

// change opens and closes addresses until they are those of spec. Connections survive that, except
// with cutOff those through an address that is no longer there.
func (d *door) change(spec Door, cutOff bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.spec, d.problem = spec, nil
	for address, open := range d.open {
		if slices.Contains(spec.Addresses, address) {
			continue
		}
		open.Close()
		delete(d.open, address)
		if cutOff {
			open.cutOff()
		}
	}
	var failures []error
	for i, address := range spec.Addresses {
		if d.open[address] != nil {
			continue
		}
		inner, err := net.Listen("tcp", address)
		if err != nil {
			err = fmt.Errorf("listen for %s: %w", d.unit.service.Name, err)
			failures = append(failures, err)
			if i == 0 {
				d.problem = err
			}
			continue
		}
		open := &listener{Listener: inner, connections: map[net.Conn]bool{}}
		d.open[address] = open
		go d.serve(open)
	}
	return errors.Join(failures...)
}

func (l *listener) cutOff() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for connection := range l.connections {
		connection.Close()
	}
}

func (l *listener) track(connection net.Conn, is bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if is {
		l.connections[connection] = true
		return
	}
	delete(l.connections, connection)
}

func (d *door) serve(open *listener) {
	d.mu.Lock()
	filter := d.spec.Filter
	d.mu.Unlock()
	if filter != nil {
		server := http.Server{
			Handler: filter(http.HandlerFunc(d.passRequest)), ReadHeaderTimeout: time.Minute,
			ConnState: func(connection net.Conn, state http.ConnState) {
				open.track(connection, state != http.StateClosed && state != http.StateHijacked)
			},
		}
		server.Serve(open) // Returns when open is closed.
		return
	}
	for {
		connection, err := open.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			d.agent.print("accept a connection for %s: %v", d.unit.service.Name, err)
			time.Sleep(time.Second) // Too many open files: they get fewer as connections end.
			continue
		}
		go func() {
			open.track(connection, true)
			defer open.track(connection, false)
			defer connection.Close()
			err := d.use(d.agent.ctx, func(target string) error { return pass(connection, target) })
			if err != nil {
				d.agent.print("connect to %s: %v", d.unit.service.Name, err)
			}
		}()
	}
}

// use runs step while the service is up, and lets the service sleep some time after the last use.
func (d *door) use(ctx context.Context, step func(target string) error) error {
	d.mu.Lock()
	d.connected++
	d.users++
	target, linger := d.spec.Target, d.spec.Linger
	d.mu.Unlock()
	held, err := d.unit.hold(ctx)
	if err == nil {
		err = step(target)
	}
	d.mu.Lock()
	d.connected--
	d.mu.Unlock()
	if held.release == nil {
		d.finishUse()
		return err
	}
	time.AfterFunc(linger, func() {
		if last := d.finishUse(); last && d.unit.service.Client == "" && !held.hasEnded() {
			d.agent.keep(d.agent.ctx, d.unit.service.Name) // It prints its own problems.
		}
		held.release()
	})
	return err
}

func (d *door) finishUse() (last bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.users--
	return d.users == 0
}

// pass copies in both directions until both have ended.
func pass(client net.Conn, target string) error {
	service, err := net.Dial("tcp", target)
	if err != nil {
		return err
	}
	defer service.Close()
	var group sync.WaitGroup
	for _, pair := range [][2]net.Conn{{client, service}, {service, client}} {
		group.Go(func() {
			if _, err := io.Copy(pair[0], pair[1]); err != nil {
				// One side is gone, so nobody waits for the rest.
				client.Close()
				service.Close()
				return
			}
			if half, ok := pair[0].(*net.TCPConn); ok {
				half.CloseWrite()
			}
		})
	}
	group.Wait()
	return nil
}

func (d *door) passRequest(w http.ResponseWriter, r *http.Request) {
	served := false
	err := d.use(r.Context(), func(target string) error {
		served = true
		proxy := httputil.ReverseProxy{Rewrite: func(out *httputil.ProxyRequest) {
			out.SetURL(&url.URL{Scheme: "http", Host: target})
			out.Out.Host = out.In.Host
		}}
		proxy.ServeHTTP(w, r)
		return nil
	})
	if err != nil && !served {
		d.agent.print("connect to %s: %v", d.unit.service.Name, err)
		http.Error(w, d.unit.service.Name+" did not start", http.StatusBadGateway)
	}
}

func (d *door) isConnected() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.connected > 0
}

// isInUse also counts those who were connected lately.
func (d *door) isInUse() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.users > 0
}

func (d *door) look() (isListening bool, problem error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.open) > 0, d.problem
}
