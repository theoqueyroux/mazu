// Package supervisor starts services when something needs them and stops them when they are idle.
// On Linux systemd does that, on macOS an agent of mazu. The rest of mazu asks here, by service.
package supervisor

// State is what a service is doing, as the user sees it.
type State string

// The states of a service. Off means that nothing listens for it.
const (
	Running  State = "running"
	Starting State = "starting"
	Stopping State = "stopping"
	Asleep   State = "asleep"
	Off      State = "off"
	Failed   State = "failed"
	Unknown  State = "unknown"
)

// Setup is what the supervisor has to know about an installation.
type Setup struct {
	// Binary is where mazu is installed.
	Binary string
	// Compose is the command that every Compose command starts with, without `docker`.
	Compose []string
	// Media is the folder of the videos.
	Media string
	// WakeDirectory holds the sockets that containers can wake services with.
	WakeDirectory string
	// LANAddress is where Jellyfin also listens, unless it is empty.
	LANAddress string
}
