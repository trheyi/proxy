package bridge

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/trheyi/proxy/detector"
)

func TestBridgeWithMockBackends(t *testing.T) {
	// Mock Docker API backend
	dockerBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"Version":"29.2.1","ApiVersion":"1.53","Path":"%s"}`, r.URL.Path)
	}))
	defer dockerBackend.Close()

	dockerAddr := strings.TrimPrefix(dockerBackend.URL, "http://")

	rt := &detector.Runtime{
		Platform:       "test",
		DockerEndpoint: dockerAddr,
		DockerNetwork:  "tcp",
	}

	cfg := Config{
		DockerListenAddr: "127.0.0.1:0",
	}

	b := New(cfg, rt)
	if err := b.Start(); err != nil {
		t.Fatalf("bridge start failed: %v", err)
	}
	defer b.Stop()

	servers := b.Servers()
	if len(servers) == 0 {
		t.Fatal("expected at least one server")
	}

	// Test Docker API through bridge
	resp, err := http.Get("http://" + servers[0].Addr() + "/version")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "29.2.1") {
		t.Errorf("unexpected response: %s", body)
	}
}

func TestBridgeNoRuntime(t *testing.T) {
	// Provide a runtime with unreachable endpoints to avoid auto-detection
	rt := &detector.Runtime{
		Platform:       "test",
		DockerEndpoint: "",
		DockerNetwork:  "",
	}

	cfg := Config{
		DockerListenAddr:     "127.0.0.1:0",
		ContainerdListenAddr: "127.0.0.1:0",
	}

	b := New(cfg, rt)
	err := b.Start()
	if err != nil {
		t.Fatalf("expected no error with empty endpoints, got: %v", err)
	}
	defer b.Stop()

	// No servers should be started since no endpoints
	if len(b.Servers()) != 0 {
		t.Errorf("expected 0 servers, got %d", len(b.Servers()))
	}
}

func TestBridgeMultipleProxies(t *testing.T) {
	dockerBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "docker-ok")
	}))
	defer dockerBackend.Close()

	dockerAddr := strings.TrimPrefix(dockerBackend.URL, "http://")

	rt := &detector.Runtime{
		Platform:           "test",
		DockerEndpoint:     dockerAddr,
		DockerNetwork:      "tcp",
		ContainerdEndpoint: dockerAddr, // reuse for testing
		ContainerdNetwork:  "tcp",
	}

	cfg := Config{
		DockerListenAddr:     "127.0.0.1:0",
		ContainerdListenAddr: "127.0.0.1:0",
	}

	b := New(cfg, rt)
	if err := b.Start(); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer b.Stop()

	if len(b.Servers()) != 2 {
		t.Errorf("expected 2 servers, got %d", len(b.Servers()))
	}
}

func TestBridgeExtraPorts(t *testing.T) {
	dockerBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "ok")
	}))
	defer dockerBackend.Close()

	dockerAddr := strings.TrimPrefix(dockerBackend.URL, "http://")

	rt := &detector.Runtime{
		Platform:       "test",
		DockerEndpoint: dockerAddr,
		DockerNetwork:  "tcp",
	}

	cfg := Config{
		DockerListenAddr: "127.0.0.1:0",
		ExtraPorts: []PortMapping{
			{ListenAddr: "127.0.0.1:0", TargetAddr: dockerAddr, TargetNetwork: "tcp"},
			{ListenAddr: "127.0.0.1:0", TargetAddr: dockerAddr, TargetNetwork: "tcp"},
		},
	}

	b := New(cfg, rt)
	if err := b.Start(); err != nil {
		t.Fatalf("start failed: %v", err)
	}
	defer b.Stop()

	// 1 docker + 2 extra = 3 servers
	if len(b.Servers()) != 3 {
		t.Errorf("expected 3 servers, got %d", len(b.Servers()))
	}
}

func TestBridgeRuntime(t *testing.T) {
	rt := &detector.Runtime{
		Platform:       "test",
		DockerEndpoint: "127.0.0.1:2375",
		DockerNetwork:  "tcp",
	}

	b := New(Config{}, rt)
	if b.Runtime() != rt {
		t.Error("runtime mismatch")
	}
}

func TestBridgeStopIdempotent(t *testing.T) {
	rt := &detector.Runtime{Platform: "test"}
	b := New(Config{}, rt)

	if err := b.Start(); err != nil {
		t.Fatalf("start failed: %v", err)
	}

	// Stop multiple times should not panic
	b.Stop()
	b.Stop()
}
