package proxy

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestHTTPProxy(t *testing.T) {
	// Start a mock backend HTTP server
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"version":"1.0","path":"%s"}`, r.URL.Path)
	}))
	defer backend.Close()

	backendAddr := strings.TrimPrefix(backend.URL, "http://")

	srv := New(Config{
		ListenAddr:    "127.0.0.1:0",
		TargetAddr:    backendAddr,
		TargetNetwork: "tcp",
		Mode:          "http",
	})

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start http proxy: %v", err)
	}
	defer srv.Stop()

	proxyAddr := srv.Addr()
	if proxyAddr == "" {
		t.Fatal("proxy addr is empty")
	}

	// Test basic proxy request
	resp, err := http.Get("http://" + proxyAddr + "/v1.53/version")
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("expected status 200, got %d", resp.StatusCode)
	}

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), `"version":"1.0"`) {
		t.Errorf("unexpected body: %s", body)
	}
	if !strings.Contains(string(body), `/v1.53/version`) {
		t.Errorf("path not forwarded correctly: %s", body)
	}
}

func TestHTTPProxyHeaders(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Custom", "test-value")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, "created")
	}))
	defer backend.Close()

	backendAddr := strings.TrimPrefix(backend.URL, "http://")

	srv := New(Config{
		ListenAddr:    "127.0.0.1:0",
		TargetAddr:    backendAddr,
		TargetNetwork: "tcp",
		Mode:          "http",
	})

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}
	defer srv.Stop()

	resp, err := http.Post("http://"+srv.Addr()+"/containers/create", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Errorf("expected 201, got %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Custom") != "test-value" {
		t.Errorf("custom header not forwarded: %s", resp.Header.Get("X-Custom"))
	}
}

func TestTCPProxy(t *testing.T) {
	// Start a mock TCP backend
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start backend: %v", err)
	}
	defer backendLn.Close()

	go func() {
		for {
			conn, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 1024)
				n, err := c.Read(buf)
				if err != nil {
					return
				}
				// Echo back with prefix
				c.Write([]byte("ECHO:" + string(buf[:n])))
			}(conn)
		}
	}()

	srv := New(Config{
		ListenAddr:    "127.0.0.1:0",
		TargetAddr:    backendLn.Addr().String(),
		TargetNetwork: "tcp",
		Mode:          "tcp",
	})

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start tcp proxy: %v", err)
	}
	defer srv.Stop()

	// Connect through proxy
	conn, err := net.DialTimeout("tcp", srv.Addr(), 2*time.Second)
	if err != nil {
		t.Fatalf("failed to connect to proxy: %v", err)
	}
	defer conn.Close()

	// Send data
	msg := "hello containerd"
	conn.Write([]byte(msg))

	// Read response
	buf := make([]byte, 1024)
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("failed to read from proxy: %v", err)
	}

	expected := "ECHO:" + msg
	if string(buf[:n]) != expected {
		t.Errorf("expected %q, got %q", expected, string(buf[:n]))
	}
}

func TestTCPProxyConcurrent(t *testing.T) {
	// Backend that echoes with a small delay
	backendLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to start backend: %v", err)
	}
	defer backendLn.Close()

	go func() {
		for {
			conn, err := backendLn.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 1024)
				n, err := c.Read(buf)
				if err != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
				c.Write(buf[:n])
			}(conn)
		}
	}()

	srv := New(Config{
		ListenAddr:    "127.0.0.1:0",
		TargetAddr:    backendLn.Addr().String(),
		TargetNetwork: "tcp",
		Mode:          "tcp",
	})

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}
	defer srv.Stop()

	// Run 20 concurrent connections
	const numConns = 20
	errs := make(chan error, numConns)

	for i := 0; i < numConns; i++ {
		go func(id int) {
			conn, err := net.DialTimeout("tcp", srv.Addr(), 2*time.Second)
			if err != nil {
				errs <- fmt.Errorf("conn %d: dial failed: %w", id, err)
				return
			}
			defer conn.Close()

			msg := fmt.Sprintf("msg-%d", id)
			conn.Write([]byte(msg))

			buf := make([]byte, 1024)
			conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, err := conn.Read(buf)
			if err != nil {
				errs <- fmt.Errorf("conn %d: read failed: %w", id, err)
				return
			}

			if string(buf[:n]) != msg {
				errs <- fmt.Errorf("conn %d: expected %q, got %q", id, msg, string(buf[:n]))
				return
			}
			errs <- nil
		}(i)
	}

	for i := 0; i < numConns; i++ {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

func TestProxyStopGracefully(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	backendAddr := strings.TrimPrefix(backend.URL, "http://")

	srv := New(Config{
		ListenAddr:    "127.0.0.1:0",
		TargetAddr:    backendAddr,
		TargetNetwork: "tcp",
		Mode:          "http",
	})

	if err := srv.Start(); err != nil {
		t.Fatalf("failed to start: %v", err)
	}

	// Verify it works
	resp, err := http.Get("http://" + srv.Addr() + "/ping")
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	resp.Body.Close()

	// Stop
	if err := srv.Stop(); err != nil {
		t.Fatalf("stop failed: %v", err)
	}

	// Verify it's stopped
	_, err = http.Get("http://" + srv.Addr() + "/ping")
	if err == nil {
		t.Error("expected connection refused after stop")
	}
}

func TestInvalidMode(t *testing.T) {
	srv := New(Config{
		ListenAddr:    "127.0.0.1:0",
		TargetAddr:    "127.0.0.1:9999",
		TargetNetwork: "tcp",
		Mode:          "invalid",
	})

	err := srv.Start()
	if err == nil {
		srv.Stop()
		t.Fatal("expected error for invalid mode")
	}
	if !strings.Contains(err.Error(), "unsupported proxy mode") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestRelay(t *testing.T) {
	// Create a pipe-like pair using net.Pipe doesn't support CloseWrite,
	// so use TCP connections instead
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	done := make(chan struct{})
	go func() {
		defer close(done)
		srvConn, err := ln.Accept()
		if err != nil {
			return
		}
		defer srvConn.Close()

		buf := make([]byte, 1024)
		srvConn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := srvConn.Read(buf)
		if err != nil {
			return
		}
		srvConn.Write([]byte("reply:" + string(buf[:n])))
	}()

	clientConn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer clientConn.Close()

	clientConn.Write([]byte("test"))
	if tc, ok := clientConn.(*net.TCPConn); ok {
		tc.CloseWrite()
	}

	buf := make([]byte, 1024)
	clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := clientConn.Read(buf)
	if err != nil {
		t.Fatalf("read failed: %v", err)
	}

	if string(buf[:n]) != "reply:test" {
		t.Errorf("expected 'reply:test', got %q", string(buf[:n]))
	}

	<-done
}
