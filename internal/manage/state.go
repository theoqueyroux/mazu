package manage

import "github.com/theoqueyroux/mazu/internal/systemd"

// stateOf says what a service is doing, as the user sees it.
func stateOf(socket, service systemd.Unit) string {
	if socket.ActiveState == "failed" {
		return "failed"
	}
	switch service.ActiveState {
	case "active":
		return "running"
	case "activating":
		return "starting"
	case "deactivating":
		return "stopping"
	case "failed":
		return "failed"
	case "inactive":
		if socket.ActiveState == "active" {
			return "asleep"
		}
		return "off"
	default:
		return "unknown"
	}
}
