package manage

import "github.com/theoqueyroux/projpira/internal/systemd"

// state is what a service is doing, as the user sees it.
type state string

const (
	stateOff      state = "off"
	stateAsleep   state = "asleep"
	stateStarting state = "starting"
	stateRunning  state = "running"
	stateStopping state = "stopping"
	stateFailed   state = "failed"
	stateUnknown  state = "unknown"
)

func stateOf(socket, service systemd.Unit) state {
	if socket.ActiveState == "failed" {
		return stateFailed
	}
	switch service.ActiveState {
	case "active":
		return stateRunning
	case "activating":
		return stateStarting
	case "deactivating":
		return stateStopping
	case "failed":
		return stateFailed
	case "inactive":
		if socket.ActiveState == "active" {
			return stateAsleep
		}
		return stateOff
	default:
		return stateUnknown
	}
}
