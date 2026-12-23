// Package stack describes the services projpira runs and renders their files.
package stack

import (
	"bytes"
	"embed"
	"fmt"
	"text/template"
)

// Project is the Compose project name; Docker labels every container with it.
const Project = "projpira"

const (
	// DockerUnit keeps the rootless daemon running while any service needs it.
	DockerUnit = "projpira-docker.service"
	// SettleUnit stops the daemon after boot or install unless something needs it.
	SettleUnit = "projpira-settle.service"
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
}

// Services lists every service in the Compose file.
var Services = []Service{
	{Name: "prowlarr", Port: 9696},
	{Name: "qbittorrent", Port: 8080, NeedsMedia: true},
	{
		Name: "sonarr", Port: 8989, NeedsMedia: true,
		Needs: []string{"prowlarr", "qbittorrent"},
	},
	{
		Name: "radarr", Port: 7878, NeedsMedia: true,
		Needs: []string{"prowlarr", "qbittorrent"},
	},
	{
		Name: "bazarr", Port: 6767, NeedsMedia: true,
		Needs: []string{"radarr", "sonarr"},
	},
	{Name: "jellyfin", Port: 8096, NeedsMedia: true},
}

// ContainerPort is the loopback port Docker publishes for the socket proxy.
func (s Service) ContainerPort() int { return s.Port + 10000 }

// Unit is the systemd unit that starts and stops the container.
func (s Service) Unit() string { return "projpira-" + s.Name + ".service" }

// Socket is the systemd unit that listens on Port.
func (s Service) Socket() string { return "projpira-" + s.Name + ".socket" }

// HoldUnit is the systemd unit that keeps the service up until it is idle.
func (s Service) HoldUnit() string { return "projpira-" + s.Name + "-hold.service" }

// Proxy is the systemd unit that forwards connections while there are any.
func (s Service) Proxy() string { return "projpira-" + s.Name + "-proxy.service" }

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
	// LANAddress is where Jellyfin also listens, unless it is empty.
	LANAddress string
}

// ComposeFile returns the Compose file that defines every service.
func ComposeFile() ([]byte, error) { return files.ReadFile("files/compose.yaml") }

// Units renders every systemd unit, keyed by file name.
func Units(host Host) (map[string][]byte, error) {
	units := make(map[string][]byte, 2+5*len(Services))
	for unit, name := range map[string]string{
		DockerUnit: "docker.service",
		SettleUnit: "settle.service",
	} {
		if err := render(units, unit, name, host, Service{}); err != nil {
			return nil, err
		}
	}
	for _, s := range Services {
		prefix := "projpira-" + s.Name
		for unit, name := range map[string]string{
			s.Unit():                  "service.service",
			s.Socket():                "service.socket",
			prefix + "-check.service": "check.service",
			s.HoldUnit():              "hold.service",
			s.Proxy():                 "proxy.service",
		} {
			if err := render(units, unit, name, host, s); err != nil {
				return nil, err
			}
		}
	}
	return units, nil
}

func render(units map[string][]byte, unit, name string, host Host, service Service) error {
	var text bytes.Buffer
	data := struct {
		Host
		Service Service
	}{host, service}
	if err := templates.ExecuteTemplate(&text, name, data); err != nil {
		return fmt.Errorf("render %s: %w", unit, err)
	}
	units[unit] = text.Bytes()
	return nil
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
