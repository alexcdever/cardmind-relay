package config

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

const placeholderAnnounce = "/dns/relay.p04.example/tcp/443/tls/ws"

func testPeerID(t *testing.T) string {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatalf("generate peer key: %v", err)
	}
	id, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatalf("peer ID: %v", err)
	}
	return id.String()
}

func configDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func baseConfig(t *testing.T) map[string]any {
	t.Helper()
	keyPath := filepath.Join(configDir(t), "identity.key")
	return map[string]any{
		"listen":            "/ip4/127.0.0.1/tcp/4001/ws",
		"announce":          placeholderAnnounce,
		"key_file":          keyPath,
		"management_listen": "127.0.0.1:4101",
		"allowed_peers":     []any{testPeerID(t)},
	}
}

func writeJSON(t *testing.T, dir string, v any) string {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return writeRaw(t, dir, string(body))
}

func writeRaw(t *testing.T, dir, body string) string {
	t.Helper()
	p := filepath.Join(dir, "relay.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadValidAndDefaults(t *testing.T) {
	dir := configDir(t)
	m := baseConfig(t)
	p := writeJSON(t, dir, m)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load valid: %v", err)
	}
	if cfg.Listen.String() != m["listen"] {
		t.Fatalf("listen = %s, want %v", cfg.Listen, m["listen"])
	}
	if cfg.Announce.String() != placeholderAnnounce {
		t.Fatalf("announce = %s", cfg.Announce)
	}
	if cfg.KeyFile != m["key_file"] {
		t.Fatalf("key_file = %q", cfg.KeyFile)
	}
	if cfg.ManagementAddr != "127.0.0.1:4101" {
		t.Fatalf("management = %q", cfg.ManagementAddr)
	}
	if len(cfg.AllowedPeers) != 1 || cfg.AllowedPeers[0].String() != m["allowed_peers"].([]any)[0] {
		t.Fatalf("allowed peers = %v", cfg.AllowedPeers)
	}
	wantDefaults := Limits{
		ReservationTTL:         10 * time.Minute,
		MaxReservations:        16,
		MaxReservationsPerPeer: 1,
		MaxReservationsPerIP:   8,
		MaxCircuitsPerPeer:     2,
		CircuitDuration:        300 * time.Second,
		CircuitBytes:           1 << 20,
		BufferSize:             2048,
		MaxStreams:             64,
		MaxConnections:         32,
		MaxMemoryBytes:         32 << 20,
	}
	if cfg.Limits != wantDefaults {
		t.Fatalf("default limits = %+v, want %+v", cfg.Limits, wantDefaults)
	}
}

func TestLoadPartialLimitsAndIPv6Loopback(t *testing.T) {
	dir := configDir(t)
	m := baseConfig(t)
	m["listen"] = "/ip6/::1/tcp/4002/ws"
	m["limits"] = map[string]any{
		"max_reservations":       3,
		"max_circuits_per_peer":  1,
		"circuit_duration_seconds": 2,
		"circuit_bytes":          4096,
		"buffer_size":            512,
		"reservation_ttl_seconds": 45,
	}
	p := writeJSON(t, dir, m)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load partial limits: %v", err)
	}
	if cfg.Limits.MaxReservations != 3 || cfg.Limits.MaxCircuitsPerPeer != 1 {
		t.Fatalf("overrides not applied: %+v", cfg.Limits)
	}
	if cfg.Limits.CircuitDuration != 2*time.Second || cfg.Limits.CircuitBytes != 4096 {
		t.Fatalf("duration/bytes not applied: %+v", cfg.Limits)
	}
	if cfg.Limits.BufferSize != 512 || cfg.Limits.ReservationTTL != 45*time.Second {
		t.Fatalf("buffer/ttl not applied: %+v", cfg.Limits)
	}
	if cfg.Limits.MaxMemoryBytes != 32<<20 {
		t.Fatalf("omitted field did not keep default: %+v", cfg.Limits)
	}
}

func TestLoadRejectsMalformedStructures(t *testing.T) {
	dir := configDir(t)
	peerA := testPeerID(t)
	peerB := testPeerID(t)
	valid := fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"%s","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["%s"]}`, placeholderAnnounce, peerA)
	secret := "p04-synthetic-secret-marker"

	cases := []struct {
		name string
		path string
	}{
		{"missing file", filepath.Join(dir, "does-not-exist.json")},
		{"relative path", "relay.json"},
		{"empty path", ""},
		{"empty json", writeRaw(t, dir, "")},
		{"not object", writeRaw(t, dir, `[]`)},
		{"invalid json", writeRaw(t, dir, `{"listen":`)},
		{"trailing data", writeRaw(t, dir, valid+` {}`)},
		{"duplicate top-level key", writeRaw(t, dir, strings.Replace(valid, `"listen":`, `"listen":"/ip4/127.0.0.1/tcp/4001/ws","listen":`, 1))},
		{"duplicate nested key", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["`+peerA+`"],"limits":{"max_streams":4,"max_streams":5}}`)},
		{"unknown top-level field", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["`+peerA+`"],"auth":{"session_signing_key":"`+secret+`"}}`)},
		{"unknown limits field", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["`+peerA+`"],"limits":{"bogus":1}}`)},
		{"old toml config", writeRaw(t, dir, "http_bind_addr = \"[::]:80\"\n[auth]\nauth_service_url = \"http://127.0.0.1:8930\"\n")},
		{"null root field", writeRaw(t, dir, `{"listen":null,"announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["`+peerA+`"]}`)},
		{"null limits", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["`+peerA+`"],"limits":null}`)},
		{"duplicate allowed peer", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["`+peerA+`","`+peerA+`"]}`)},
		{"wrong allowed type", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["`+peerA+`",`+peerB+`]}`)},
		{"empty allowed", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":[]}`)},
		{"invalid peer id", writeRaw(t, dir, `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"`+placeholderAnnounce+`","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["not-a-peer"]}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(tc.path)
			if err == nil {
				t.Fatalf("Load(%s) succeeded, want failure", tc.name)
			}
			if strings.Contains(err.Error(), secret) {
				t.Fatal("error leaked config secret")
			}
		})
	}

	for _, field := range []string{"listen", "announce", "key_file", "management_listen", "allowed_peers"} {
		t.Run("missing "+field, func(t *testing.T) {
			m := baseConfig(t)
			delete(m, field)
			if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
				t.Fatalf("missing %s accepted", field)
			}
		})
	}
}

func TestLoadRejectsIllegalAddresses(t *testing.T) {
	cases := map[string]map[string]any{
		"listen wildcard ipv4":   {"listen": "/ip4/0.0.0.0/tcp/4001/ws"},
		"listen private ipv4":    {"listen": "/ip4/192.168.1.5/tcp/4001/ws"},
		"listen loopback dns":    {"listen": "/dns4/localhost/tcp/4001/ws"},
		"listen zero port":       {"listen": "/ip4/127.0.0.1/tcp/0/ws"},
		"listen bad port":        {"listen": "/ip4/127.0.0.1/tcp/70000/ws"},
		"listen missing ws":      {"listen": "/ip4/127.0.0.1/tcp/4001"},
		"listen tls ws":          {"listen": "/ip4/127.0.0.1/tcp/4001/tls/ws"},
		"listen ipv6 wildcard":   {"listen": "/ip6/::/tcp/4001/ws"},
		"listen bad multiaddr":   {"listen": "not/a/multiaddr"},
		"listen extra component": {"listen": "/ip4/127.0.0.1/tcp/4001/ws/p2p-circuit"},
		"announce ip":            {"announce": "/ip4/203.0.113.1/tcp/443/tls/ws"},
		"announce port 80":       {"announce": "/dns4/relay.p04.example/tcp/80/tls/ws"},
		"announce missing tls":   {"announce": "/dns4/relay.p04.example/tcp/443/ws"},
		"announce missing ws":    {"announce": "/dns4/relay.p04.example/tcp/443/tls"},
		"announce localhost":     {"announce": "/dns4/localhost/tcp/443/tls/ws"},
		"announce local":         {"announce": "/dns4/relay.local/tcp/443/tls/ws"},
		"announce test tld":      {"announce": "/dns4/relay.test/tcp/443/tls/ws"},
		"announce invalid tld":   {"announce": "/dns4/relay.invalid/tcp/443/tls/ws"},
		"announce single label":  {"announce": "/dns4/relay/tcp/443/tls/ws"},
		"announce bad label":     {"announce": "/dns4/-bad.p04.example/tcp/443/tls/ws"},
		"announce bad multiaddr": {"announce": "not/a/multiaddr"},
		"announce extra":         {"announce": "/dns4/relay.p04.example/tcp/443/tls/ws/p2p/12D3KooW"},
		"announce dnsaddr":       {"announce": "/dnsaddr/relay.p04.example/tcp/443/tls/ws"},
		"management wildcard":    {"management_listen": "0.0.0.0:4101"},
		"management private":     {"management_listen": "192.168.1.5:4101"},
		"management hostname":    {"management_listen": "localhost:4101"},
		"management zero port":   {"management_listen": "127.0.0.1:0"},
		"management no port":     {"management_listen": "127.0.0.1"},
		"key relative":           {"key_file": "identity.key"},
		"key dirty":              {"key_file": "/tmp/./identity.key"},
	}
	for name, override := range cases {
		t.Run(name, func(t *testing.T) {
			m := baseConfig(t)
			for k, v := range override {
				m[k] = v
			}
			if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
				t.Fatalf("%s accepted", name)
			}
		})
	}
}

func TestLoadRejectsInvalidLimits(t *testing.T) {
	badValues := map[string]any{
		"reservation_ttl_seconds": 0,
		"max_reservations":        0,
		"max_reservations_per_peer": -1,
		"max_reservations_per_ip":   0,
		"max_circuits_per_peer":     0,
		"circuit_duration_seconds":  0,
		"circuit_bytes":             0,
		"buffer_size":               0,
		"max_streams":               0,
		"max_connections":           0,
		"max_memory_bytes":          0,
	}
	for field, value := range badValues {
		t.Run(field, func(t *testing.T) {
			m := baseConfig(t)
			m["limits"] = map[string]any{field: value}
			if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
				t.Fatalf("limits.%s=%v accepted", field, value)
			}
		})
	}
	tooLarge := map[string]map[string]any{
		"max_reservations":        {"max_reservations": 100000},
		"max_circuits_per_peer":   {"max_circuits_per_peer": 10000},
		"circuit_duration_seconds": {"circuit_duration_seconds": 100000000},
		"circuit_bytes":           {"circuit_bytes": 1 << 40},
		"buffer_size":             {"buffer_size": 1 << 20},
		"max_memory_bytes":        {"max_memory_bytes": 1 << 50},
	}
	for name, limit := range tooLarge {
		t.Run(name+" too large", func(t *testing.T) {
			m := baseConfig(t)
			m["limits"] = limit
			if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
				t.Fatalf("%s accepted", name)
			}
		})
	}
	for _, bad := range []any{"not-int", 1.5, true, []any{1}} {
		m := baseConfig(t)
		m["limits"] = map[string]any{"max_reservations": bad}
		if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
			t.Fatalf("non-integer limit %v accepted", bad)
		}
	}
}
