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

// SettleUnit stops the daemon after boot or install unless something needs it.
const SettleUnit = "projpira-settle.service"

// DockerUnit keeps the rootless daemon running while any service needs it.
const DockerUnit = "projpira-docker.service"

//go:embed files
var files embed.FS

var templates = template.Must(template.ParseFS(files, "files/*.service", "files/*.socket"))

// Service is one container and the loopback port that wakes it.
type Service struct {
	Name string
	Port int
}

// Services lists every service in the Compose file.
var Services = []Service{
	{Name: "prowlarr", Port: 9696},
	{Name: "sonarr", Port: 8989},
	{Name: "radarr", Port: 7878},
	{Name: "bazarr", Port: 6767},
}

// ContainerPort is the loopback port Docker publishes for the socket proxy.
func (s Service) ContainerPort() int { return s.Port + 10000 }

// Unit is the systemd unit that starts and stops the container.
func (s Service) Unit() string { return "projpira-" + s.Name + ".service" }

// Socket is the systemd unit that listens on Port.
func (s Service) Socket() string { return "projpira-" + s.Name + ".socket" }

func (s Service) proxy() string { return "projpira-" + s.Name + "-proxy.service" }

// Sockets lists the socket units of every service.
func Sockets() []string {
	units := make([]string, len(Services))
	for i, s := range Services {
		units[i] = s.Socket()
	}
	return units
}

// Commands holds the absolute commands that the systemd units run.
type Commands struct {
	Binary      string
	Compose     string
	SocketProxy string
}

// ComposeFile returns the Compose file that defines every service.
func ComposeFile() ([]byte, error) { return files.ReadFile("files/compose.yaml") }

// Units renders every systemd unit, keyed by file name.
func Units(commands Commands) (map[string][]byte, error) {
	units := make(map[string][]byte, 2+3*len(Services))
	render := func(unit, name string, service Service) error {
		var text bytes.Buffer
		data := struct {
			Commands
			Service Service
		}{commands, service}
		if err := templates.ExecuteTemplate(&text, name, data); err != nil {
			return fmt.Errorf("render %s: %w", unit, err)
		}
		units[unit] = text.Bytes()
		return nil
	}
	for unit, name := range map[string]string{
		DockerUnit: "docker.service",
		SettleUnit: "settle.service",
	} {
		if err := render(unit, name, Service{}); err != nil {
			return nil, err
		}
	}
	for _, s := range Services {
		for unit, name := range map[string]string{
			s.Unit():   "service.service",
			s.proxy():  "proxy.service",
			s.Socket(): "service.socket",
		} {
			if err := render(unit, name, s); err != nil {
				return nil, err
			}
		}
	}
	return units, nil
}
