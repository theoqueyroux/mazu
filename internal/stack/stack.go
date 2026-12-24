// Package stack describes the services mazu runs and renders their files.
package stack

import (
	"bytes"
	"embed"
	"fmt"
	"slices"
	"text/template"
)

// Project is the Compose project name; Docker labels every container with it.
const Project = "mazu"

const (
	// DockerUnit keeps the rootless daemon running while any service needs it.
	DockerUnit = "mazu-docker.service"
	// SettleUnit stops the daemon after boot or install unless something needs it.
	SettleUnit = "mazu-settle.service"
)

//go:embed files
var files embed.FS

var templates = template.Must(template.ParseFS(files, "files/*.service", "files/*.socket"))

// Service is one container and the loopback port that wakes it.
type Service struct {
	Name string
	Port int
	// NeedsMedia is set for services that only run while the media disk is mounted.
	NeedsMedia bool
	// Needs names the services this one calls; they start with it and stay up for it.
	Needs []string
	// Meanwhile names those of Needs that this one starts next to instead of after: it does not
	// call them while it starts. It only counts as started once they have.
	Meanwhile []string
	// Client names the only service that can reach this one, which then has no port on the host, no
	// login and no configuration to keep.
	Client string
}

// Services lists every service in the Compose file.
var Services = []Service{
	{Name: "prowlarr", Port: 9696},
	{Name: "qbittorrent", Port: 8080, NeedsMedia: true},
	{
		Name: "sonarr", Port: 8989, NeedsMedia: true,
		Needs: []string{"prowlarr", "qbittorrent"}, Meanwhile: []string{"prowlarr"},
	},
	{
		Name: "radarr", Port: 7878, NeedsMedia: true,
		Needs: []string{"prowlarr", "qbittorrent"}, Meanwhile: []string{"prowlarr"},
	},
	{
		Name: "bazarr", Port: 6767, NeedsMedia: true,
		Needs: []string{"radarr", "sonarr"}, Meanwhile: []string{"radarr", "sonarr"},
	},
	{Name: "jellyfin", Port: 8096, NeedsMedia: true},
	{Name: "flaresolverr", Client: "prowlarr"},
}

// Solvers lists the services that wake for this one alone.
func (s Service) Solvers() []Service {
	return slices.DeleteFunc(slices.Clone(Services), func(other Service) bool {
		return other.Client != s.Name
	})
}

// StartsAfter reports whether need has to be up before this service starts.
func (s Service) StartsAfter(need string) bool { return !slices.Contains(s.Meanwhile, need) }

// ContainerPort is the loopback port Docker publishes for the socket proxy.
func (s Service) ContainerPort() int { return s.Port + 10000 }

// Unit is the systemd unit that starts and stops the container.
func (s Service) Unit() string { return "mazu-" + s.Name + ".service" }

// Socket is the systemd unit that listens on Port.
func (s Service) Socket() string { return "mazu-" + s.Name + ".socket" }

// HoldUnit is the systemd unit that keeps the service up until it is idle.
func (s Service) HoldUnit() string { return "mazu-" + s.Name + "-hold.service" }

// Proxy is the systemd unit that forwards connections while there are any.
func (s Service) Proxy() string { return "mazu-" + s.Name + "-proxy.service" }

// ConfigVolume is the Docker volume mounted at /config.
func (s Service) ConfigVolume() string {
	if s.Name == "jellyfin" {
		return Project + "_jellyfin-config"
	}
	return Project + "_" + s.Name
}

// Sockets lists the socket units of every service.
func Sockets() []string {
	units := make([]string, len(Services))
	for i, s := range Services {
		units[i] = s.Socket()
	}
	return units
}

// Host holds what the systemd units take from the machine: absolute commands and the
// mount unit of the media path.
type Host struct {
	Binary      string
	Compose     string
	SocketProxy string
	MediaMount  string
	// WakeDirectory holds the sockets that containers can wake services with.
	WakeDirectory string
	// LANAddress is where Jellyfin also listens, unless it is empty.
	LANAddress string
}

// ComposeFile returns the Compose file that defines every service.
func ComposeFile() ([]byte, error) { return files.ReadFile("files/compose.yaml") }

// Units renders every systemd unit, keyed by file name.
func Units(host Host) (map[string][]byte, error) {
	type unitTemplate struct {
		name    string
		service Service
	}
	specs := map[string]unitTemplate{
		DockerUnit: {name: "docker.service"},
		SettleUnit: {name: "settle.service"},
	}
	for _, s := range Services {
		specs[s.Unit()] = unitTemplate{"service.service", s}
		specs[s.Socket()] = unitTemplate{"service.socket", s}
		if s.Client != "" {
			specs[s.Proxy()] = unitTemplate{"gate.service", s}
			continue
		}
		specs[s.Proxy()] = unitTemplate{"proxy.service", s}
		specs[s.HoldUnit()] = unitTemplate{"hold.service", s}
		specs["mazu-"+s.Name+"-check.service"] = unitTemplate{"check.service", s}
	}

	units := make(map[string][]byte, len(specs))
	for unit, spec := range specs {
		var text bytes.Buffer
		data := struct {
			Host
			Service Service
		}{host, spec.service}
		if err := templates.ExecuteTemplate(&text, spec.name, data); err != nil {
			return nil, fmt.Errorf("render %s: %w", unit, err)
		}
		units[unit] = text.Bytes()
	}
	return units, nil
}

// ByName returns the service called name. Names are constants, so a wrong one is a bug.
func ByName(name string) Service {
	for _, s := range Services {
		if s.Name == name {
			return s
		}
	}
	panic("no service is called " + name)
}
