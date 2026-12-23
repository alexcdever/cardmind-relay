package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRunUsageErrors(t *testing.T) {
	cases := [][]string{
		nil,
		{"unknown"},
		{"init"},
		{"init", "-key"},
		{"init", "-key", ""},
		{"init", "-key", "", "extra"},
		{"serve"},
		{"serve", "-config"},
		{"serve", "-config", ""},
		{"serve", "-config", "/tmp/relay.json", "extra"},
	}
	for _, args := range cases {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 {
			t.Fatalf("run(%v) = %d, want 2", args, code)
		}
		if errOut.Len() == 0 {
			t.Fatalf("run(%v) stderr empty", args)
		}
	}
}

func TestRunInitPrintsOnlyPeerID(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	var out, errOut bytes.Buffer
	if code := run([]string{"init", "-key", keyPath}, &out, &errOut); code != 0 {
		t.Fatalf("init exit = %d, stderr=%q", code, errOut.String())
	}
	text := strings.TrimSuffix(out.String(), "\n")
	if text == "" || strings.Contains(text, "\n") {
		t.Fatalf("init stdout = %q, want single peer ID line", out.String())
	}
	var second bytes.Buffer
	if code := run([]string{"init", "-key", keyPath}, &second, &errOut); code == 0 {
		t.Fatal("second init succeeded")
	}
}

func TestCLIArgsSkipsProgramName(t *testing.T) {
	saved := os.Args
	t.Cleanup(func() { os.Args = saved })
	os.Args = []string{"cardmind-relay", "init", "-key", "/tmp/x"}
	got := cliArgs()
	if len(got) != 3 || got[0] != "init" {
		t.Fatalf("cliArgs = %v, want args without program name", got)
	}
}

func writeMainTestConfig(t *testing.T, dir, keyPath string, peers []string) string {
	t.Helper()
	cfg := map[string]any{
		"listen":            "/ip4/127.0.0.1/tcp/44101/ws",
		"announce":          "/dns/relay.p04.example/tcp/443/tls/ws",
		"key_file":          keyPath,
		"management_listen": "127.0.0.1:44102",
		"allowed_peers":     peers,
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

func TestRunServeFailsOnBadConfigAndIdentity(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"serve", "-config", filepath.Join(dir, "missing.json")}, &out, &errOut); code != 1 {
		t.Fatalf("bad config exit = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "serve:") {
		t.Fatalf("bad config stderr = %q", errOut.String())
	}
	keyPath := filepath.Join(dir, "missing.key")
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := writeMainTestConfig(t, dir, keyPath, []string{pid.String()})
	out.Reset()
	errOut.Reset()
	if code := run([]string{"serve", "-config", cfgPath}, &out, &errOut); code != 1 {
		t.Fatalf("bad identity exit = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "serve:") {
		t.Fatalf("bad identity stderr = %q", errOut.String())
	}
}

func TestRunServeFailsWhenStartCannotBind(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	id, err := identity.Init(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	wsPort := blocker.Addr().(*net.TCPAddr).Port
	mgmtLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mgmtPort := mgmtLn.Addr().(*net.TCPAddr).Port
	_ = mgmtLn.Close()
	cfg := map[string]any{
		"listen":            fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", wsPort),
		"announce":          "/dns/relay.p04.example/tcp/443/tls/ws",
		"key_file":          keyPath,
		"management_listen": fmt.Sprintf("127.0.0.1:%d", mgmtPort),
		"allowed_peers":     []string{id.String()},
	}
	body, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "busy.json")
	if err := os.WriteFile(cfgPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"serve", "-config", cfgPath}, &out, &errOut); code != 1 {
		t.Fatalf("serve with busy WS port exit = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "serve:") {
		t.Fatalf("serve start failure stderr = %q", errOut.String())
	}
}

func TestRunServeFailsOnInvalidSessionEnvironment(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	id, err := identity.Init(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := writeMainTestConfig(t, dir, keyPath, []string{id.String()})
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"verify key only", map[string]string{"RELAY_LICENSE_VERIFY_KEY": "verify-only-marker"}},
		{"signing key only", map[string]string{"RELAY_SESSION_SIGNING_KEY": strings.Repeat("s", 31) + "z"}},
		{"short signing key", map[string]string{
			"RELAY_LICENSE_VERIFY_KEY":  "verify-short-marker",
			"RELAY_SESSION_SIGNING_KEY": strings.Repeat("s", 30) + "z",
		}},
		{"invalid licensing URL", map[string]string{
			"RELAY_LICENSE_URL":         "ftp://127.0.0.1:8930/marker",
			"RELAY_LICENSE_VERIFY_KEY":  "verify-url-marker",
			"RELAY_SESSION_SIGNING_KEY": strings.Repeat("s", 32),
		}},
		{"invalid project", map[string]string{
			"RELAY_PROJECT_ID":          "../project-marker",
			"RELAY_LICENSE_VERIFY_KEY":  "verify-project-marker",
			"RELAY_SESSION_SIGNING_KEY": strings.Repeat("s", 32),
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, key := range []string{"RELAY_LICENSE_VERIFY_KEY", "RELAY_LICENSE_URL", "RELAY_SESSION_SIGNING_KEY", "RELAY_PROJECT_ID"} {
				t.Setenv(key, "")
			}
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			var out, errOut bytes.Buffer
			if code := run([]string{"serve", "-config", cfgPath}, &out, &errOut); code != 1 {
				t.Fatalf("exit = %d, want 1; stdout=%q stderr=%q", code, out.String(), errOut.String())
			}
			if strings.Contains(out.String(), "peer_id=") {
				t.Fatalf("invalid environment started the service: %q", out.String())
			}
			if !strings.Contains(errOut.String(), "serve:") {
				t.Fatalf("stderr = %q", errOut.String())
			}
			for _, value := range tc.env {
				if value != "" && strings.Contains(errOut.String(), value) {
					t.Fatalf("stderr leaked environment value %q: %q", value, errOut.String())
				}
			}
		})
	}
}

func TestRunServeStartsAndStopsOnSignal(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	id, err := identity.Init(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := writeMainTestConfig(t, dir, keyPath, []string{id.String()})
	out := &syncBuffer{}
	errOut := &syncBuffer{}
	done := make(chan int, 1)
	go func() {
		done <- run([]string{"serve", "-config", cfgPath}, out, errOut)
	}()
	deadline := time.Now().Add(1 * time.Second)
	for !strings.Contains(out.String(), "peer_id=") {
		if time.Now().After(deadline) {
			t.Fatalf("serve did not print peer_id; stderr=%q", errOut.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("serve exit = %d, want 0", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve did not exit after SIGTERM")
	}
	if errOut.String() != "" {
		t.Fatalf("serve stderr = %q, want empty", errOut.String())
	}
}
