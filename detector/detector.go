// Package detector provides automatic detection of container runtime endpoints
// across different platforms (Linux, macOS, Windows/WSL2).
package detector

import (
	"fmt"
	"net"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Runtime holds the detected container runtime endpoints.
type Runtime struct {
	Platform           string `json:"platform"`
	DockerEndpoint     string `json:"docker_endpoint"`
	ContainerdEndpoint string `json:"containerd_endpoint"`
	DockerNetwork      string `json:"docker_network"`      // "tcp" or "unix"
	ContainerdNetwork  string `json:"containerd_network"`   // "tcp" or "unix"
}

// Detect automatically discovers container runtime endpoints for the current platform.
func Detect() (*Runtime, error) {
	switch runtime.GOOS {
	case "linux":
		return detectLinux()
	case "darwin":
		return detectDarwin()
	case "windows":
		return detectWindows()
	default:
		return nil, fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}
}

func detectLinux() (*Runtime, error) {
	r := &Runtime{Platform: "linux"}

	// Docker: try unix socket first, then TCP
	if isReachable("unix", "/var/run/docker.sock") {
		r.DockerEndpoint = "/var/run/docker.sock"
		r.DockerNetwork = "unix"
	} else if isReachable("tcp", "127.0.0.1:2375") {
		r.DockerEndpoint = "127.0.0.1:2375"
		r.DockerNetwork = "tcp"
	}

	// containerd: try unix socket first, then TCP
	if isReachable("unix", "/run/containerd/containerd.sock") {
		r.ContainerdEndpoint = "/run/containerd/containerd.sock"
		r.ContainerdNetwork = "unix"
	} else if isReachable("tcp", "127.0.0.1:2376") {
		r.ContainerdEndpoint = "127.0.0.1:2376"
		r.ContainerdNetwork = "tcp"
	}

	if r.DockerEndpoint == "" && r.ContainerdEndpoint == "" {
		return nil, fmt.Errorf("no container runtime found on linux")
	}
	return r, nil
}

func detectDarwin() (*Runtime, error) {
	r := &Runtime{Platform: "darwin"}

	// Docker Desktop for Mac socket locations
	sockPaths := []string{
		homeDir() + "/.docker/run/docker.sock",
		"/var/run/docker.sock",
	}
	for _, p := range sockPaths {
		if isReachable("unix", p) {
			r.DockerEndpoint = p
			r.DockerNetwork = "unix"
			break
		}
	}

	// containerd via Colima or Lima
	containerdPaths := []string{
		homeDir() + "/.colima/default/containerd.sock",
		"/run/containerd/containerd.sock",
	}
	for _, p := range containerdPaths {
		if isReachable("unix", p) {
			r.ContainerdEndpoint = p
			r.ContainerdNetwork = "unix"
			break
		}
	}

	// Fallback: TCP
	if r.DockerEndpoint == "" && isReachable("tcp", "127.0.0.1:2375") {
		r.DockerEndpoint = "127.0.0.1:2375"
		r.DockerNetwork = "tcp"
	}
	if r.ContainerdEndpoint == "" && isReachable("tcp", "127.0.0.1:2376") {
		r.ContainerdEndpoint = "127.0.0.1:2376"
		r.ContainerdNetwork = "tcp"
	}

	if r.DockerEndpoint == "" && r.ContainerdEndpoint == "" {
		return nil, fmt.Errorf("no container runtime found on macOS")
	}
	return r, nil
}

func detectWindows() (*Runtime, error) {
	r := &Runtime{Platform: "windows"}

	// Try Docker Desktop TCP first (127.0.0.1:2375)
	if isReachable("tcp", "127.0.0.1:2375") {
		r.DockerEndpoint = "127.0.0.1:2375"
		r.DockerNetwork = "tcp"
	}

	if isReachable("tcp", "127.0.0.1:2376") {
		r.ContainerdEndpoint = "127.0.0.1:2376"
		r.ContainerdNetwork = "tcp"
	}

	// Try WSL2 if local TCP not available
	if r.DockerEndpoint == "" || r.ContainerdEndpoint == "" {
		wslIP, err := getWSLIP()
		if err == nil && wslIP != "" {
			if r.DockerEndpoint == "" && isReachable("tcp", wslIP+":2375") {
				r.DockerEndpoint = wslIP + ":2375"
				r.DockerNetwork = "tcp"
			}
			if r.ContainerdEndpoint == "" && isReachable("tcp", wslIP+":2376") {
				r.ContainerdEndpoint = wslIP + ":2376"
				r.ContainerdNetwork = "tcp"
			}
		}
	}

	// Try named pipe for Docker Desktop
	if r.DockerEndpoint == "" {
		if isReachable("unix", `\\.\pipe\docker_engine`) {
			r.DockerEndpoint = `\\.\pipe\docker_engine`
			r.DockerNetwork = "unix"
		}
	}

	if r.DockerEndpoint == "" && r.ContainerdEndpoint == "" {
		return nil, fmt.Errorf("no container runtime found on windows")
	}
	return r, nil
}

// GetWSLIP returns the IP address of the default WSL2 distribution.
func getWSLIP() (string, error) {
	out, err := exec.Command("wsl", "-d", "Ubuntu", "--", "hostname", "-I").Output()
	if err != nil {
		return "", fmt.Errorf("failed to get WSL IP: %w", err)
	}
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) == 0 {
		return "", fmt.Errorf("empty WSL IP output")
	}
	return parts[0], nil
}

func isReachable(network, address string) bool {
	conn, err := net.DialTimeout(network, address, 2*time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func homeDir() string {
	if h, err := exec.Command("sh", "-c", "echo $HOME").Output(); err == nil {
		return strings.TrimSpace(string(h))
	}
	return ""
}
