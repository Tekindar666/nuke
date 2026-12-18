package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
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
}

type Container struct {
	Name   string
	Status string
	Color  string
}

func fetchContainers() ([]Container, error) {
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

	containers := make([]Container, 0, len(raw))
	for _, c := range raw {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		health := ""
		if c.Health != nil {
			health = c.Health.Status
		}
		containers = append(containers, Container{
			Name:   name,
			Status: c.Status,
			Color:  containerColor(c.State, health),
		})
	}

	slices.SortFunc(containers, func(a, b Container) int {
		return strings.Compare(a.Name, b.Name)
	})

	return containers, nil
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
