package relay_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServeRejectsAnnounceIPAndNumericHosts(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, relayIDText := initRelayKey(t, bin, dir)
	invalid := []string{
		"/dns/127.0.0.1/tcp/443/tls/ws",
		"/dns4/127.0.0.1/tcp/443/tls/ws",
		"/dns/192.168.1.10/tcp/443/tls/ws",
		"/dns/8.8.8.8/tcp/443/tls/ws",
		"/dns/127.1/tcp/443/tls/ws",
		"/dns4/127.0.0.1/tcp/443/tls/ws",
		"/dns6/127.0.0.1/tcp/443/tls/ws",
		"/dns/2130706433/tcp/443/tls/ws",
		"/dns/relay.123/tcp/443/tls/ws",
		"/dns/relay.p04.example./tcp/443/tls/ws",
		"/dns4/relay.local/tcp/443/tls/ws",
		"/dns4/RELAY.LOCAL/tcp/443/tls/ws",
		"/dns4/relay.local./tcp/443/tls/ws",
		"/dns4/relay.localhost/tcp/443/tls/ws",
		"/dns4/relay.test/tcp/443/tls/ws",
		"/dns4/relay.invalid/tcp/443/tls/ws",
		"/dns4/relay.home.arpa/tcp/443/tls/ws",
		"/dns6/::1/tcp/443/tls/ws",
	}
	for i, announce := range invalid {
		t.Run(fmt.Sprintf("case%d", i), func(t *testing.T) {
			cfgDir := t.TempDir()
			if err := os.Chmod(cfgDir, 0o700); err != nil {
				t.Fatal(err)
			}
			cfg := map[string]any{
				"listen":            fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", freeLoopbackPort(t)),
				"announce":          announce,
				"key_file":          keyPath,
				"management_listen": fmt.Sprintf("127.0.0.1:%d", freeLoopbackPort(t)),
				"allowed_peers":     []string{relayIDText},
			}
			body, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(cfgDir, "relay.json")
			if err := os.WriteFile(cfgPath, body, 0o600); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code, timedOut := boundedCLI(t, bin, 800*time.Millisecond, "serve", "-config", cfgPath)
			if timedOut || code <= 0 || strings.Contains(stdout, "peer_id=") {
				t.Fatalf("serve accepted or did not actively reject announce %s: code=%d timedOut=%v stdout=%q stderr=%q", announce, code, timedOut, stdout, stderr)
			}
		})
	}
}

func TestServeRejectsAnnounceReservedUseTLDs(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, relayIDText := initRelayKey(t, bin, dir)
	reserved := []string{
		"/dns/relay.onion/tcp/443/tls/ws",
		"/dns4/relay.alt/tcp/443/tls/ws",
		"/dns6/RELAY.ONION/tcp/443/tls/ws",
		"/dns/RELAY.ALT/tcp/443/tls/ws",
		"/dns/deep.relay.onion/tcp/443/tls/ws",
		"/dns/deep.relay.alt/tcp/443/tls/ws",
		"/dns/relay.localhost/tcp/443/tls/ws",
		"/dns/relay.home.arpa/tcp/443/tls/ws",
	}
	for i, announce := range reserved {
		t.Run(fmt.Sprintf("case%d", i), func(t *testing.T) {
			cfgDir := t.TempDir()
			if err := os.Chmod(cfgDir, 0o700); err != nil {
				t.Fatal(err)
			}
			cfg := map[string]any{
				"listen":            fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", freeLoopbackPort(t)),
				"announce":          announce,
				"key_file":          keyPath,
				"management_listen": fmt.Sprintf("127.0.0.1:%d", freeLoopbackPort(t)),
				"allowed_peers":     []string{relayIDText},
			}
			body, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			cfgPath := filepath.Join(cfgDir, "relay.json")
			if err := os.WriteFile(cfgPath, body, 0o600); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code, timedOut := boundedCLI(t, bin, 800*time.Millisecond, "serve", "-config", cfgPath)
			if timedOut || code <= 0 || strings.Contains(stdout, "peer_id=") {
				t.Fatalf("serve accepted or did not actively reject reserved announce %s: code=%d timedOut=%v stdout=%q stderr=%q", announce, code, timedOut, stdout, stderr)
			}
		})
	}
}
