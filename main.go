package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/trheyi/proxy/bridge"
)

func main() {
	dockerAddr := flag.String("docker", "0.0.0.0:2375", "Listen address for Docker API proxy")
	containerdAddr := flag.String("containerd", "0.0.0.0:2376", "Listen address for containerd API proxy")
	extraPorts := flag.String("ports", "", "Extra port mappings, e.g. '8080:target:8080,3000:target:3000'")
	flag.Parse()

	cfg := bridge.Config{
		DockerListenAddr:     *dockerAddr,
		ContainerdListenAddr: *containerdAddr,
	}

	if *extraPorts != "" {
		for _, mapping := range strings.Split(*extraPorts, ",") {
			parts := strings.Split(strings.TrimSpace(mapping), ":")
			if len(parts) == 3 {
				cfg.ExtraPorts = append(cfg.ExtraPorts, bridge.PortMapping{
					ListenAddr:    "0.0.0.0:" + parts[0],
					TargetAddr:    parts[1] + ":" + parts[2],
					TargetNetwork: "tcp",
				})
			} else if len(parts) == 1 {
				cfg.ExtraPorts = append(cfg.ExtraPorts, bridge.PortMapping{
					ListenAddr:    "0.0.0.0:" + parts[0],
					TargetAddr:    "127.0.0.1:" + parts[0],
					TargetNetwork: "tcp",
				})
			}
		}
	}

	b := bridge.New(cfg, nil)
	if err := b.Start(); err != nil {
		log.Fatalf("failed to start bridge: %v", err)
	}

	rt := b.Runtime()
	fmt.Printf("\nContainer Runtime Bridge started\n")
	fmt.Printf("  Platform:   %s\n", rt.Platform)
	if rt.DockerEndpoint != "" {
		fmt.Printf("  Docker:     %s -> %s/%s\n", *dockerAddr, rt.DockerNetwork, rt.DockerEndpoint)
	}
	if rt.ContainerdEndpoint != "" {
		fmt.Printf("  containerd: %s -> %s/%s\n", *containerdAddr, rt.ContainerdNetwork, rt.ContainerdEndpoint)
	}
	for _, pm := range cfg.ExtraPorts {
		fmt.Printf("  Port:       %s -> %s\n", pm.ListenAddr, pm.TargetAddr)
	}
	fmt.Printf("\nPress Ctrl+C to stop\n")

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	fmt.Println("\nShutting down...")
	b.Stop()
}
