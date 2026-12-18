package relay

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/identity"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func testConfig(t *testing.T, wsPort, mgmtPort int) (config.Config, identity.Identity) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	if _, err := identity.Init(keyPath); err != nil {
		t.Fatal(err)
	}
	id, err := identity.Load(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/%d/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:%d","allowed_peers":[%q]}`, wsPort, keyPath, mgmtPort, id.ID.String())
	cfgPath := filepath.Join(dir, "relay.json")
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, id
}

func httpGet(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			b.Write(buf[:n])
		}
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String(), resp.Header
}

func TestServiceStartHealthMetricsAndClose(t *testing.T) {
	wsPort, mgmtPort := freePort(t), freePort(t)
	cfg, id := testConfig(t, wsPort, mgmtPort)
	svc := New(cfg, id)
	if err := svc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if svc.Metrics() == nil {
		t.Fatal("Metrics returned nil")
	}
	code, body, header := httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort))
	if code != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
		t.Fatalf("healthz = %d %q", code, body)
	}
	var health struct {
		Status string `json:"status"`
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal([]byte(body), &health); err != nil {
		t.Fatalf("healthz JSON: %v", err)
	}
	if health.Status != "ok" || health.PeerID != id.ID.String() {
		t.Fatalf("healthz body = %+v", health)
	}
	code, body, _ = httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/metrics", mgmtPort))
	if code != http.StatusOK || !strings.Contains(body, "cardmind_relay_forwarded_bytes_total 0") {
		t.Fatalf("metrics = %d %q", code, body)
	}
	code, _, _ = httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/unknown", mgmtPort))
	if code != http.StatusNotFound {
		t.Fatalf("unknown management endpoint = %d", code)
	}
	code, body, _ = httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", wsPort))
	if code == http.StatusOK || strings.Contains(body, "peer_id") {
		t.Fatalf("WS port exposed management endpoint: %d %q", code, body)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for _, port := range []int{wsPort, mgmtPort} {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatalf("port %d not released: %v", port, err)
		}
		_ = ln.Close()
	}
}

func TestServiceRejectsBusyPorts(t *testing.T) {
	t.Run("busy management port", func(t *testing.T) {
		wsPort, mgmtPort := freePort(t), freePort(t)
		blocker, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", mgmtPort))
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Close()
		cfg, id := testConfig(t, wsPort, mgmtPort)
		svc := New(cfg, id)
		if err := svc.Start(); err == nil {
			_ = svc.Close()
			t.Fatal("Start succeeded with busy management port")
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", wsPort))
		if err != nil {
			t.Fatalf("WS port leaked after failed Start: %v", err)
		}
		_ = ln.Close()
	})
	t.Run("busy ws port", func(t *testing.T) {
		wsPort, mgmtPort := freePort(t), freePort(t)
		blocker, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", wsPort))
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Close()
		cfg, id := testConfig(t, wsPort, mgmtPort)
		svc := New(cfg, id)
		if err := svc.Start(); err == nil {
			_ = svc.Close()
			t.Fatal("Start succeeded with busy WS port")
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", mgmtPort))
		if err != nil {
			t.Fatalf("management port leaked after failed Start: %v", err)
		}
		_ = ln.Close()
	})
}
