package detector

import (
	"net"
	"runtime"
	"testing"
)

func TestIsReachable(t *testing.T) {
	// Start a local TCP listener
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start listener: %v", err)
	}
	defer ln.Close()

	// Should be reachable
	if !isReachable("tcp", ln.Addr().String()) {
		t.Errorf("expected %s to be reachable", ln.Addr())
	}

	// Should not be reachable (random high port)
	if isReachable("tcp", "127.0.0.1:59999") {
		t.Error("expected 127.0.0.1:59999 to be unreachable")
	}
}

func TestIsReachableUnreachable(t *testing.T) {
	// Unreachable address should return false (may be instant refuse or timeout)
	result := isReachable("tcp", "127.0.0.1:59998")
	if result {
		t.Error("expected unreachable port to return false")
	}

	// Invalid network type
	result = isReachable("invalid", "127.0.0.1:59998")
	if result {
		t.Error("expected invalid network to return false")
	}
}

func TestDetect(t *testing.T) {
	rt, err := Detect()

	// On CI or machines without container runtimes, this may fail — that's OK
	if err != nil {
		t.Skipf("no container runtime detected (expected in some environments): %v", err)
	}

	if rt.Platform == "" {
		t.Error("platform should not be empty")
	}
	if rt.Platform != runtime.GOOS {
		t.Errorf("expected platform %s, got %s", runtime.GOOS, rt.Platform)
	}

	// At least one endpoint should be detected
	if rt.DockerEndpoint == "" && rt.ContainerdEndpoint == "" {
		t.Error("at least one endpoint should be detected")
	}

	t.Logf("detected runtime: %+v", rt)
}

func TestDetectPlatformMatch(t *testing.T) {
	rt, err := Detect()
	if err != nil {
		t.Skipf("skipping: %v", err)
	}

	switch runtime.GOOS {
	case "windows":
		if rt.Platform != "windows" {
			t.Errorf("expected windows, got %s", rt.Platform)
		}
		// On Windows, endpoints should be TCP (WSL2 or Docker Desktop)
		if rt.DockerEndpoint != "" && rt.DockerNetwork != "tcp" && rt.DockerNetwork != "unix" {
			t.Errorf("unexpected docker network type on windows: %s", rt.DockerNetwork)
		}
	case "linux":
		if rt.Platform != "linux" {
			t.Errorf("expected linux, got %s", rt.Platform)
		}
	case "darwin":
		if rt.Platform != "darwin" {
			t.Errorf("expected darwin, got %s", rt.Platform)
		}
	}
}

func TestRuntimeStruct(t *testing.T) {
	r := &Runtime{
		Platform:           "linux",
		DockerEndpoint:     "/var/run/docker.sock",
		ContainerdEndpoint: "/run/containerd/containerd.sock",
		DockerNetwork:      "unix",
		ContainerdNetwork:  "unix",
	}

	if r.Platform != "linux" {
		t.Errorf("expected linux, got %s", r.Platform)
	}
	if r.DockerEndpoint != "/var/run/docker.sock" {
		t.Errorf("unexpected docker endpoint: %s", r.DockerEndpoint)
	}
	if r.DockerNetwork != "unix" {
		t.Errorf("unexpected docker network: %s", r.DockerNetwork)
	}
}
