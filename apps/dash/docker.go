package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

const dockerSocket = "/var/run/docker.sock"

var dockerClient = &http.Client{
	Timeout: 5 * time.Second,
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", dockerSocket)
		},
	},
}

type dockerContainer struct {
	Names  []string `json:"Names"`
	State  string   `json:"State"`
	Status string   `json:"Status"`
	// Added in Docker Engine API v1.52 (Docker 29).
	Health *struct {
		Status string `json:"Status"`
	} `json:"Health"`
	Ports []dockerPort `json:"Ports"`
}

// dockerPort is a container port. Exposed but unpublished ports have no IP or PublicPort.
type dockerPort struct {
	IP         string `json:"IP"`
	PublicPort uint16 `json:"PublicPort"`
	Type       string `json:"Type"`
}

type Container struct {
	Name   string
	Status string
	Color  string
}

func listContainers() ([]dockerContainer, error) {
	// The host part is ignored; the transport always dials the socket.
	resp, err := dockerClient.Get("http://docker/containers/json?all=1")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker: unexpected status %s", resp.Status)
	}

	var raw []dockerContainer
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("docker: decode: %w", err)
	}
	return raw, nil
}

func (c dockerContainer) name() string {
	if len(c.Names) == 0 {
		return ""
	}
	return strings.TrimPrefix(c.Names[0], "/")
}

func fetchContainers() ([]Container, error) {
	raw, err := listContainers()
	if err != nil {
		return nil, err
	}

	containers := make([]Container, 0, len(raw))
	for _, c := range raw {
		health := ""
		if c.Health != nil {
			health = c.Health.Status
		}
		containers = append(containers, Container{
			Name:   c.name(),
			Status: c.Status,
			Color:  containerColor(c.State, health),
		})
	}

	slices.SortFunc(containers, func(a, b Container) int {
		return strings.Compare(a.Name, b.Name)
	})

	return containers, nil
}

// portBinding is a container port published on a host address.
type portBinding struct {
	name  string
	proto string
	addr  netip.Addr
	port  uint16
}

// fetchBindings lists the host ports that Docker publishes for containers.
func fetchBindings() ([]portBinding, error) {
	raw, err := listContainers()
	if err != nil {
		return nil, err
	}
	return publishedBindings(raw), nil
}

func publishedBindings(raw []dockerContainer) []portBinding {
	var bindings []portBinding
	for _, c := range raw {
		for _, p := range c.Ports {
			addr, err := netip.ParseAddr(p.IP)
			if err != nil || p.PublicPort == 0 {
				continue
			}
			bindings = append(bindings, portBinding{c.name(), p.Type, addr.Unmap(), p.PublicPort})
		}
	}
	return bindings
}

func containerColor(state, health string) string {
	switch state {
	case "running":
		if health == "unhealthy" || health == "starting" {
			return "yellow"
		}
		return "green"
	case "restarting", "paused":
		return "yellow"
	default:
		return "red"
	}
}

func handleDocker(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	containers, err := fetchContainers()
	if err != nil {
		log.Printf("docker: %v", err)
		w.WriteHeader(http.StatusBadGateway)
		if err := templates.ExecuteTemplate(w, "docker-error", nil); err != nil {
			log.Printf("docker: render error: %v", err)
		}
		return
	}

	if err := templates.ExecuteTemplate(w, "docker", containers); err != nil {
		log.Printf("docker: render: %v", err)
	}
}
