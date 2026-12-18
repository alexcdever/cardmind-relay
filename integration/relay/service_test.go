package relay_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func writeStrictConfig(t *testing.T, dir string, wsPort, mgmtPort int, keyPath string, peers []string) string {
	t.Helper()
	return writeStrictConfigWithLimits(t, dir, wsPort, mgmtPort, keyPath, peers, nil)
}

func writeStrictConfigWithLimits(t *testing.T, dir string, wsPort, mgmtPort int, keyPath string, peers []string, limits map[string]any) string {
	t.Helper()
	cfg := map[string]any{
		"listen":            fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", wsPort),
		"announce":          "/dns/relay.p04.example/tcp/443/tls/ws",
		"key_file":          keyPath,
		"management_listen": fmt.Sprintf("127.0.0.1:%d", mgmtPort),
		"allowed_peers":     peers,
	}
	if limits != nil {
		cfg["limits"] = limits
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "relay.json")
	if err := os.WriteFile(cfgPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return cfgPath
}

func waitHealthz(t *testing.T, url string, timeout time.Duration) (string, time.Duration) {
	t.Helper()
	start := time.Now()
	client := &http.Client{Timeout: 500 * time.Millisecond}
	deadline := start.Add(timeout)
	for {
		resp, err := client.Get(url)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return string(body), time.Since(start)
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("healthz not ready within %v", timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func httpGetStatus(t *testing.T, url string) (int, string) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp.StatusCode, string(body)
}

func parseMetricsText(t *testing.T, body string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(body), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("malformed metric line %q", line)
		}
		v, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			t.Fatalf("metric %s value %q: %v", fields[0], fields[1], err)
		}
		out[fields[0]] = v
	}
	return out
}

func assertPortReleased(t *testing.T, port int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			_ = ln.Close()
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("port %d not released: %v", port, err)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestServiceLifecycleHealthMetricsAndRestart(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	initOut, initErr, code := runCLI(t, bin, "init", "-key", keyPath)
	if code != 0 {
		t.Fatalf("init failed: %d %s", code, initErr)
	}
	peerID := strings.TrimSpace(initOut)
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfig(t, dir, wsPort, mgmtPort, keyPath, []string{validPeerString(t)})

	proc := startServe(t, bin, cfgPath)
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort)
	body, elapsed := waitHealthz(t, healthURL, 10*time.Second)
	if elapsed >= 10*time.Second {
		t.Fatalf("healthz took %v, want under 10s", elapsed)
	}
	var health struct {
		Status string `json:"status"`
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal([]byte(body), &health); err != nil {
		t.Fatalf("healthz body %q: %v", body, err)
	}
	if health.Status != "ok" || health.PeerID != peerID {
		t.Fatalf("healthz = %+v, want peer %s", health, peerID)
	}

	metricsCode, metricsBody := httpGetStatus(t, fmt.Sprintf("http://127.0.0.1:%d/metrics", mgmtPort))
	if metricsCode != http.StatusOK {
		t.Fatalf("metrics status = %d", metricsCode)
	}
	metrics := parseMetricsText(t, metricsBody)
	for _, key := range []string{"cardmind_relay_reservations_total", "cardmind_relay_forwarded_connections_total", "cardmind_relay_forwarded_bytes_total"} {
		if _, ok := metrics[key]; !ok {
			t.Fatalf("metrics missing %s: %v", key, metrics)
		}
	}
	for _, path := range []string{"/", "/metrics/", "/other"} {
		if status, _ := httpGetStatus(t, fmt.Sprintf("http://127.0.0.1:%d%s", mgmtPort, path)); status != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, status)
		}
	}
	wsClient := &http.Client{Timeout: 2 * time.Second}
	for _, path := range []string{"/healthz", "/metrics"} {
		resp, err := wsClient.Get(fmt.Sprintf("http://127.0.0.1:%d%s", wsPort, path))
		if err != nil {
			continue
		}
		wsBody, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK || strings.Contains(string(wsBody), "cardmind_relay_") || strings.Contains(string(wsBody), peerID) {
			t.Fatalf("WS port %s exposed management response: %d %q", path, resp.StatusCode, wsBody)
		}
	}

	signalAt := time.Now()
	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit after SIGTERM = %d, want 0; stderr=%q", code, proc.stderr.String())
	}
	if time.Since(signalAt) >= 10*time.Second {
		t.Fatalf("serve exit after SIGTERM took %v", time.Since(signalAt))
	}
	assertPortReleased(t, wsPort)
	assertPortReleased(t, mgmtPort)

	restarted := startServe(t, bin, cfgPath)
	body2, _ := waitHealthz(t, healthURL, 10*time.Second)
	var health2 struct {
		Status string `json:"status"`
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal([]byte(body2), &health2); err != nil {
		t.Fatalf("restarted healthz body %q: %v", body2, err)
	}
	if health2.PeerID != peerID {
		t.Fatalf("restarted peer_id = %q, want %q", health2.PeerID, peerID)
	}
	if code := restarted.stop(t); code != 0 {
		t.Fatalf("restarted serve exit = %d, want 0", code)
	}
	assertPortReleased(t, wsPort)
	assertPortReleased(t, mgmtPort)
}

func httpMethodStatus(t *testing.T, method, url string) (int, http.Header) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("new request %s %s: %v", method, url, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, resp.Header
}

func TestManagementEndpointsRejectNonGETIncludingHEAD(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	if _, stderr, code := runCLI(t, bin, "init", "-key", keyPath); code != 0 {
		t.Fatalf("init failed: %d %s", code, stderr)
	}
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfig(t, dir, wsPort, mgmtPort, keyPath, []string{validPeerString(t)})
	proc := startServe(t, bin, cfgPath)
	waitHealthz(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort), 10*time.Second)

	base := fmt.Sprintf("http://127.0.0.1:%d", mgmtPort)
	for _, path := range []string{"/healthz", "/metrics"} {
		if status, _ := httpMethodStatus(t, http.MethodGet, base+path); status != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200", path, status)
		}
		for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodPatch} {
			status, header := httpMethodStatus(t, method, base+path)
			if status != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s status = %d, want 405", method, path, status)
			}
			if allow := header.Get("Allow"); allow != http.MethodGet {
				t.Fatalf("%s %s Allow = %q, want %q", method, path, allow, http.MethodGet)
			}
		}
	}
	for _, path := range []string{"/", "/metrics/", "/other"} {
		if status, _ := httpMethodStatus(t, http.MethodGet, base+path); status != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, status)
		}
	}
	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d, want 0; stderr=%q", code, proc.stderr.String())
	}
	assertPortReleased(t, mgmtPort)
}
