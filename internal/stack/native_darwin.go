package stack

// Native reports whether the service runs outside Docker, which has no access to the hardware that
// converts videos.
func (s Service) Native() bool { return s.Name == "jellyfin" }

// ComposeChanges returns a Compose file to read after the one of ComposeFile.
func ComposeChanges() ([]byte, error) { return files.ReadFile("files/compose-macos.yaml") }

// The version of Jellyfin for macOS, which should be the one in images.json. The sum is of the disk
// image, which Jellyfin publishes without one.
const (
	JellyfinVersion = "12.4"
	JellyfinSum     = "504c0e201e4d9374403300622317b9a6b8b86f860a2a52eea5734f9abf70769d"
	JellyfinURL     = "https://repo.jellyfin.org/files/server/macos/stable/v" + JellyfinVersion +
		"/arm64/jellyfin_" + JellyfinVersion + "-arm64.dmg"
)

// SolverPort is the loopback port that wakes FlareSolverr, whose container has no other way to the
// host. Its container listens on SolverContainerPort.
const (
	SolverPort          = 8191
	SolverContainerPort = SolverPort + 10000
)
