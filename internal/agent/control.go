package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/theoqueyroux/mazu/internal/supervisor"
)

// serve answers other processes of mazu, one request for each connection.
func (a *Agent) serve(control net.Listener) {
	for {
		connection, err := control.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			a.print("accept a request: %v", err)
			time.Sleep(time.Second)
			continue
		}
		a.count(1)
		go func() {
			defer a.count(-1)
			defer connection.Close()
			if err := a.answer(connection); err != nil {
				a.print("answer a request: %v", err)
			}
		}()
	}
}

func (a *Agent) count(change int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clients += change
	a.lastUse = time.Now()
}

func (a *Agent) answer(connection net.Conn) error {
	var request supervisor.Request
	decoder := json.NewDecoder(connection)
	err := decoder.Decode(&request)
	if errors.Is(err, io.EOF) {
		return nil // Only a look at whether the agent is there.
	}
	if err != nil {
		return err
	}
	for _, service := range request.Services {
		if a.units[service] == nil {
			return fmt.Errorf("no service is called %q", service)
		}
	}
	// The end of the connection is the end of the request, also when its process was killed.
	ctx, cancel := context.WithCancel(a.ctx)
	defer cancel()
	go func() {
		defer cancel()
		io.Copy(io.Discard, connection)
	}()
	if request.Do == supervisor.HoldThem {
		return a.holdFor(ctx, connection, request.Services)
	}
	if request.Do == supervisor.Renew && a.work.Outdated() && !a.isConnected() {
		a.control.Close() // The next request is for the new agent.
		err := reply(connection, supervisor.Answer{}, nil)
		a.leave <- ErrRenew
		return err
	}
	answer, err := a.act(ctx, request)
	return reply(connection, answer, err)
}

func reply(connection net.Conn, answer supervisor.Answer, err error) error {
	if err != nil {
		answer.Error = err.Error()
	}
	return json.NewEncoder(connection).Encode(answer)
}

func (a *Agent) holdFor(ctx context.Context, connection net.Conn, services []string) error {
	holds, failures := make([]hold, len(services)), make([]error, len(services))
	var group sync.WaitGroup
	for i, service := range services {
		group.Go(func() { holds[i], failures[i] = a.units[service].hold(ctx) })
	}
	group.Wait()
	defer func() {
		for _, held := range holds {
			if held.release != nil {
				held.release()
			}
		}
	}()
	failure := errors.Join(failures...)
	if ctx.Err() != nil {
		return nil // Nobody waits any more.
	}
	if err := reply(connection, supervisor.Answer{}, failure); err != nil || failure != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (a *Agent) act(
	ctx context.Context, request supervisor.Request,
) (answer supervisor.Answer, err error) {
	switch request.Do {
	case supervisor.Ask:
		for _, service := range request.Services {
			listening, problem := a.doors[service].look()
			state := a.units[service].show(listening)
			if problem != nil {
				state = supervisor.Failed
			}
			answer.States = append(answer.States, state)
			answer.InUse = append(answer.InUse, a.doors[service].isInUse())
		}
	case supervisor.KeepThem:
		err = each(request.Services, func(service string) error { return a.keep(ctx, service) })
	case supervisor.CheckThem:
		err = each(request.Services, func(service string) error {
			a.check(service)
			return nil
		})
	case supervisor.StopThem:
		err = each(request.Services, func(service string) error {
			return a.units[service].stop(nil)
		})
	case supervisor.Settle:
		err = each(request.Services, func(service string) error { return a.settle(ctx, service) })
	case supervisor.Plan:
		err = each(request.Services, func(service string) error {
			return a.memory.plan(service, request.At, time.Now())
		})
	case supervisor.Listen, supervisor.Reopen, supervisor.CutOff:
		a.lookAtDisk()
		if request.Do == supervisor.Listen {
			err = a.memory.setListening(true)
		}
		err = errors.Join(err, a.listen(request.Do == supervisor.CutOff))
		if request.Do == supervisor.Listen {
			a.resume()
		}
	case supervisor.StopAll:
		err = a.stopAll()
	case supervisor.Renew:
		// Somebody is connected, so the agent does it later by itself.
	default:
		err = fmt.Errorf("the agent does not know the request %q", request.Do)
	}
	return answer, err
}

func each(services []string, step func(service string) error) error {
	var failures []error
	for _, service := range services {
		failures = append(failures, step(service))
	}
	return errors.Join(failures...)
}
