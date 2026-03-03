// Package bridge provides the main orchestration layer that combines
// runtime detection with proxy servers to expose container APIs to the LAN.
package bridge

import (
	"fmt"
	"log"
	"sync"

	"github.com/trheyi/proxy/detector"
	"github.com/trheyi/proxy/proxy"
)

// Config holds the bridge configuration.
type Config struct {
	// DockerListenAddr is the address to expose Docker API on, e.g. "0.0.0.0:2375"
	DockerListenAddr string `json:"docker_listen_addr"`

	// ContainerdListenAddr is the address to expose containerd API on, e.g. "0.0.0.0:2376"
	ContainerdListenAddr string `json:"containerd_listen_addr"`

	// ExtraPorts is a list of additional ports to forward (for container port access)
	ExtraPorts []PortMapping `json:"extra_ports,omitempty"`
}

// PortMapping defines a port forwarding rule.
type PortMapping struct {
	ListenAddr    string `json:"listen_addr"`
	TargetAddr    string `json:"target_addr"`
	TargetNetwork string `json:"target_network"`
}

// Bridge manages multiple proxy servers.
type Bridge struct {
	config  Config
	runtime *detector.Runtime
	servers []*proxy.Server
	mu      sync.Mutex
}

// New creates a new Bridge with the given config.
// If runtime is nil, it will be auto-detected.
func New(cfg Config, rt *detector.Runtime) *Bridge {
	return &Bridge{
		config:  cfg,
		runtime: rt,
	}
}

// Start detects runtimes (if needed) and starts all proxy servers.
func (b *Bridge) Start() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.runtime == nil {
		rt, err := detector.Detect()
		if err != nil {
			return fmt.Errorf("runtime detection failed: %w", err)
		}
		b.runtime = rt
	}

	log.Printf("platform: %s", b.runtime.Platform)

	// Docker API proxy
	if b.runtime.DockerEndpoint != "" && b.config.DockerListenAddr != "" {
		mode := "http"
		cfg := proxy.Config{
			ListenAddr:    b.config.DockerListenAddr,
			TargetAddr:    b.runtime.DockerEndpoint,
			TargetNetwork: b.runtime.DockerNetwork,
			Mode:          mode,
		}
		srv := proxy.New(cfg)
		if err := srv.Start(); err != nil {
			return fmt.Errorf("failed to start docker proxy: %w", err)
		}
		b.servers = append(b.servers, srv)
		log.Printf("docker API proxy: %s -> %s/%s",
			cfg.ListenAddr, cfg.TargetNetwork, cfg.TargetAddr)
	}

	// containerd API proxy (gRPC = raw TCP)
	if b.runtime.ContainerdEndpoint != "" && b.config.ContainerdListenAddr != "" {
		cfg := proxy.Config{
			ListenAddr:    b.config.ContainerdListenAddr,
			TargetAddr:    b.runtime.ContainerdEndpoint,
			TargetNetwork: b.runtime.ContainerdNetwork,
			Mode:          "tcp",
		}
		srv := proxy.New(cfg)
		if err := srv.Start(); err != nil {
			return fmt.Errorf("failed to start containerd proxy: %w", err)
		}
		b.servers = append(b.servers, srv)
		log.Printf("containerd API proxy: %s -> %s/%s",
			cfg.ListenAddr, cfg.TargetNetwork, cfg.TargetAddr)
	}

	// Extra port forwarding
	for _, pm := range b.config.ExtraPorts {
		cfg := proxy.Config{
			ListenAddr:    pm.ListenAddr,
			TargetAddr:    pm.TargetAddr,
			TargetNetwork: pm.TargetNetwork,
			Mode:          "tcp",
		}
		srv := proxy.New(cfg)
		if err := srv.Start(); err != nil {
			log.Printf("warning: failed to start port proxy %s: %v", pm.ListenAddr, err)
			continue
		}
		b.servers = append(b.servers, srv)
		log.Printf("port proxy: %s -> %s/%s",
			cfg.ListenAddr, cfg.TargetNetwork, cfg.TargetAddr)
	}

	return nil
}

// Runtime returns the detected runtime info.
func (b *Bridge) Runtime() *detector.Runtime {
	return b.runtime
}

// Servers returns all running proxy servers.
func (b *Bridge) Servers() []*proxy.Server {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.servers
}

// Stop gracefully shuts down all proxy servers.
func (b *Bridge) Stop() error {
	b.mu.Lock()
	defer b.mu.Unlock()

	var lastErr error
	for _, srv := range b.servers {
		if err := srv.Stop(); err != nil {
			lastErr = err
			log.Printf("error stopping server: %v", err)
		}
	}
	b.servers = nil
	return lastErr
}
