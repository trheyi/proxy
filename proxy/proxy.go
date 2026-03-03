// Package proxy provides TCP and HTTP reverse proxy functionality
// for forwarding Docker API and containerd gRPC traffic.
package proxy

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync"
	"time"
)

// Config holds the proxy configuration.
type Config struct {
	// ListenAddr is the address to listen on, e.g. "0.0.0.0:2375"
	ListenAddr string

	// TargetAddr is the backend address to forward to, e.g. "172.18.x.x:2375"
	TargetAddr string

	// TargetNetwork is the network type of the target: "tcp" or "unix"
	TargetNetwork string

	// Mode is the proxy mode: "http" for HTTP reverse proxy, "tcp" for raw TCP forwarding
	Mode string
}

// Server represents a running proxy server.
type Server struct {
	config   Config
	listener net.Listener
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// New creates a new proxy server with the given config.
func New(cfg Config) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		config: cfg,
		ctx:    ctx,
		cancel: cancel,
	}
}

// Start begins listening and proxying connections.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.config.ListenAddr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", s.config.ListenAddr, err)
	}
	s.listener = ln

	switch s.config.Mode {
	case "http":
		return s.startHTTP()
	case "tcp":
		return s.startTCP()
	default:
		return fmt.Errorf("unsupported proxy mode: %s", s.config.Mode)
	}
}

// Addr returns the listener address, useful when using port 0 for testing.
func (s *Server) Addr() string {
	if s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// Stop gracefully shuts down the proxy server.
func (s *Server) Stop() error {
	s.cancel()
	if s.listener != nil {
		s.listener.Close()
	}
	s.wg.Wait()
	return nil
}

func (s *Server) startHTTP() error {
	var transport http.RoundTripper
	if s.config.TargetNetwork == "unix" {
		transport = &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return net.DialTimeout("unix", s.config.TargetAddr, 5*time.Second)
			},
		}
	} else {
		transport = &http.Transport{
			DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		}
	}

	var targetURL *url.URL
	if s.config.TargetNetwork == "unix" {
		targetURL = &url.URL{Scheme: "http", Host: "localhost"}
	} else {
		targetURL = &url.URL{Scheme: "http", Host: s.config.TargetAddr}
	}

	rp := &httputil.ReverseProxy{
		Director: func(req *http.Request) {
			req.URL.Scheme = targetURL.Scheme
			req.URL.Host = targetURL.Host
			req.Host = targetURL.Host
		},
		Transport: transport,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("proxy error: %v", err)
			w.WriteHeader(http.StatusBadGateway)
		},
	}

	srv := &http.Server{
		Handler: rp,
	}

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := srv.Serve(s.listener); err != nil && err != http.ErrServerClosed {
			log.Printf("http proxy serve error: %v", err)
		}
	}()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		<-s.ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutCtx)
	}()

	return nil
}

func (s *Server) startTCP() error {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, err := s.listener.Accept()
			if err != nil {
				select {
				case <-s.ctx.Done():
					return
				default:
					log.Printf("tcp accept error: %v", err)
					continue
				}
			}
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				s.handleTCPConn(conn)
			}()
		}
	}()
	return nil
}

func (s *Server) handleTCPConn(clientConn net.Conn) {
	defer clientConn.Close()

	var backendConn net.Conn
	var err error

	if s.config.TargetNetwork == "unix" {
		backendConn, err = net.DialTimeout("unix", s.config.TargetAddr, 5*time.Second)
	} else {
		backendConn, err = net.DialTimeout("tcp", s.config.TargetAddr, 5*time.Second)
	}
	if err != nil {
		log.Printf("failed to connect to backend %s/%s: %v", s.config.TargetNetwork, s.config.TargetAddr, err)
		return
	}
	defer backendConn.Close()

	Relay(clientConn, backendConn)
}

// Relay copies data bidirectionally between two connections.
func Relay(a, b net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		io.Copy(b, a)
		if tc, ok := b.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
	}()

	go func() {
		defer wg.Done()
		io.Copy(a, b)
		if tc, ok := a.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
	}()

	wg.Wait()
}
