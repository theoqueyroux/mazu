// Package config stores the user's choices and the credentials mazu generates.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/theoqueyroux/mazu/internal/files"
	"github.com/theoqueyroux/mazu/internal/servarr"
	"github.com/theoqueyroux/mazu/internal/stack"
	"github.com/theoqueyroux/mazu/internal/tailscale"
)

// defaultUsername is the account of every service until the user chooses one.
const defaultUsername = "mazu"

// Login opens every service.
type Login struct{ Username, Password string }

// generatedPassword matches what rand.Text returns, which nobody types.
var generatedPassword = regexp.MustCompile(`^[A-Z2-7]{26}$`)

// Generated reports whether mazu made the password, so that the user may have never seen it.
func (l Login) Generated() bool { return generatedPassword.MatchString(l.Password) }

// Config survives every rerun of install. It holds secrets, so only its owner may read it.
type Config struct {
	Media string
	// MediaID tells the media disk from any other that is mounted in its place.
	MediaID string
	// MediaLocation says on which filesystem Media is and where, or is empty if nothing tells.
	MediaLocation string
	Login         Login
	// APIKeys maps a service to the key mazu generated for it.
	APIKeys map[string]string
	// PreviousLogin is set while the services change from it to Login.
	PreviousLogin *Login
	// JellyfinKey is made by Jellyfin itself, which accepts no other.
	JellyfinKey string
	// Tailnet has no ports when mazu publishes nothing there.
	Tailnet tailscale.Published
	// TailnetOff means that the user no longer wants these rules, but mazu could not remove them.
	TailnetOff bool
	// TailnetRequests adds Radarr and Sonarr there.
	TailnetRequests bool
	// LANAddress is where Jellyfin listens for the local network, if anywhere.
	LANAddress string
	// Ports maps a service to the port it has instead of its usual one, which was taken.
	Ports map[string]int `json:",omitempty"`
	// Asked is set once somebody at a terminal answered what install asks besides the folder.
	Asked bool
	// Preference is the quality for all titles, which versions before each title had its own saved.
	// While it is there, their profiles and limits still have to be replaced.
	Preference json.RawMessage `json:",omitempty"`
	// LastChoice is what MCP offers first for the next title, except for the quality.
	LastChoice servarr.Choice
}

// UsesTailnet reports whether the user wants mazu to publish there.
func (c Config) UsesTailnet() bool { return c.Tailnet.Name != "" && !c.TailnetOff }

// OpensRequests reports whether Radarr and Sonarr belong on the tailnet, if anything does.
func (c Config) OpensRequests() bool { return c.TailnetRequests }

// Port is where the service listens for users.
func (c Config) Port(service string) int {
	if port, ok := c.Ports[service]; ok {
		return port
	}
	return stack.ByName(service).Port
}

// Store reads and writes the configuration in one directory.
type Store struct{ Directory string }

func (s Store) path() string { return filepath.Join(s.Directory, "config.json") }

// PasswordFile holds the password alone, for the user to read.
func (s Store) PasswordFile() string { return filepath.Join(s.Directory, "password") }

// ErrNotInstalled means that install has not run yet.
var ErrNotInstalled = errors.New("mazu is not installed; run `mazu install`")

// Load returns the saved configuration or ErrNotInstalled.
func (s Store) Load() (Config, error) {
	content, err := os.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, ErrNotInstalled
	}
	if err != nil {
		return Config{}, err
	}
	var config Config
	if err := json.Unmarshal(content, &config); err != nil {
		return Config{}, fmt.Errorf("read %s: %w", s.path(), err)
	}
	return config, nil
}

// Save writes the configuration and the password file.
func (s Store) Save(config Config) error {
	content, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}
	if err := files.Write(s.PasswordFile(), []byte(config.Login.Password+"\n"), 0o600); err != nil {
		return err
	}
	return files.Write(s.path(), content, 0o600)
}

// New returns a configuration for media with fresh credentials.
func New(media, mediaID string) Config {
	config := Config{
		Media:   media,
		MediaID: mediaID,
		Login:   Login{defaultUsername, rand.Text()},
		APIKeys: map[string]string{},
	}
	config.AddKeys()
	return config
}

// AddKeys generates a key for each service that has none, such as one a new version adds.
func (c *Config) AddKeys() {
	for service := range KeyVariables {
		if c.APIKeys[service] == "" {
			c.APIKeys[service] = newKey()
		}
	}
}

// newKey returns 32 hexadecimal digits, the only format every service accepts.
func newKey() string {
	key := make([]byte, 16)
	rand.Read(key) // Never fails: crypto/rand crashes the program instead.
	return hex.EncodeToString(key)
}

// KeyVariables names the services that take a generated API key, and the variable it is in.
var KeyVariables = map[string]string{
	"bazarr":   "DYNACONF_AUTH__APIKEY",
	"prowlarr": "PROWLARR__AUTH__APIKEY",
	"radarr":   "RADARR__AUTH__APIKEY",
	"sonarr":   "SONARR__AUTH__APIKEY",
}

// EnvironmentFiles returns what Compose reads next to its file, keyed by relative path.
func (c Config) EnvironmentFiles() map[string][]byte {
	environment := map[string][]byte{".env": fmt.Appendf(nil, "MAZU_MEDIA='%s'\n", c.Media)}
	for service, variable := range KeyVariables {
		// Bazarr parses the value and needs the inner quotes to see text in a key of digits.
		value := c.APIKeys[service]
		if service == "bazarr" {
			value = `'"` + value + `"'`
		}
		environment["secrets/"+service+".env"] = fmt.Appendf(nil, "%s=%s\n", variable, value)
	}
	return environment
}
