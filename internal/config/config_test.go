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
		"max_reservations":         3,
		"max_circuits_per_peer":    1,
		"circuit_duration_seconds": 2,
		"circuit_bytes":            4096,
		"buffer_size":              512,
		"reservation_ttl_seconds":  45,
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
		"reservation_ttl_seconds":   0,
		"max_reservations":          0,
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
		"max_reservations":         {"max_reservations": 100000},
		"max_circuits_per_peer":    {"max_circuits_per_peer": 10000},
		"circuit_duration_seconds": {"circuit_duration_seconds": 100000000},
		"circuit_bytes":            {"circuit_bytes": 1 << 40},
		"buffer_size":              {"buffer_size": 1 << 20},
		"max_memory_bytes":         {"max_memory_bytes": 1 << 50},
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

func TestLoadConfigFileErrorsAndSizeBoundary(t *testing.T) {
	dir := configDir(t)
	base := baseConfig(t)
	body, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filepath.Join(dir, "missing.json")); err == nil || !strings.Contains(err.Error(), "config file unavailable") {
		t.Fatalf("missing config error = %v", err)
	}
	if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "config file unreadable") {
		t.Fatalf("directory config error = %v", err)
	}
	unreadable := filepath.Join(dir, "unreadable.json")
	if err := os.WriteFile(unreadable, body, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(unreadable); err == nil || !strings.Contains(err.Error(), "config file unavailable") {
		t.Fatalf("unreadable config error = %v", err)
	}
	empty := writeRaw(t, dir, "")
	if _, err := Load(empty); err == nil || !strings.Contains(err.Error(), "size invalid") {
		t.Fatalf("empty config error = %v", err)
	}

	base["key_file"] = "/tmp/key"
	compact, err := json.Marshal(base)
	if err != nil {
		t.Fatal(err)
	}
	pad := maxConfigBytes - len(compact)
	exact := writeRaw(t, dir, strings.Repeat(" ", pad)+string(compact))
	cfg, err := Load(exact)
	if err != nil {
		t.Fatalf("exact max config rejected: %v", err)
	}
	if cfg.KeyFile != "/tmp/key" {
		t.Fatalf("exact max config key_file = %q", cfg.KeyFile)
	}
	over := writeRaw(t, dir, " "+strings.Repeat(" ", pad)+string(compact))
	if _, err := Load(over); err == nil || !strings.Contains(err.Error(), "size invalid") {
		t.Fatalf("over max config error = %v", err)
	}
}

func TestLoadJSONEntryErrorMessageVariants(t *testing.T) {
	dir := configDir(t)
	cases := []string{
		`{`,
		`{"listen": }`,
		`{"listen": tru}`,
		`{"allowed_peers": [}`,
		`{"limits": {] }`,
		`{"listen": "x",}`,
		`["not-object"]`,
		`{"listen": "x"} trailing`,
	}
	for _, body := range cases {
		_, err := Load(writeRaw(t, dir, body))
		if err == nil {
			t.Fatalf("malformed JSON %q accepted", body)
		}
	}
}

func TestAllowedPeersErrorVariants(t *testing.T) {
	peerA := testPeerID(t)
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"not array", `"x"`, "non-empty array"},
		{"null", `null`, "non-empty array"},
		{"object", `{}`, "non-empty array"},
		{"empty", `[]`, "non-empty array"},
		{"number entry", `[1]`, "non-empty strings"},
		{"null entry", `[null]`, "non-empty strings"},
		{"empty entry", `[""]`, "non-empty strings"},
		{"invalid entry", `["not-a-peer"]`, "invalid peer ID"},
		{"duplicate entry", `["` + peerA + `","` + peerA + `"]`, "duplicate peer ID"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"` + placeholderAnnounce + `","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":` + tc.raw + `}`
			_, err := Load(writeRaw(t, configDir(t), body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLimitsBoundaryAndTypeErrors(t *testing.T) {
	minLimits := map[string]any{
		"reservation_ttl_seconds": 1, "max_reservations": 1, "max_reservations_per_peer": 1,
		"max_reservations_per_ip": 1, "max_circuits_per_peer": 1, "circuit_duration_seconds": 1,
		"circuit_bytes": 1, "buffer_size": 512, "max_streams": 1, "max_connections": 1,
		"max_memory_bytes": 1 << 20,
	}
	maxLimits := map[string]any{
		"reservation_ttl_seconds": 604800, "max_reservations": 4096, "max_reservations_per_peer": 64,
		"max_reservations_per_ip": 4096, "max_circuits_per_peer": 256, "circuit_duration_seconds": 86400,
		"circuit_bytes": int64(1 << 30), "buffer_size": 65536, "max_streams": 65536, "max_connections": 65536,
		"max_memory_bytes": int64(8 << 30),
	}
	for name, limits := range map[string]map[string]any{"min": minLimits, "max": maxLimits} {
		t.Run(name, func(t *testing.T) {
			m := baseConfig(t)
			m["limits"] = limits
			if _, err := Load(writeJSON(t, configDir(t), m)); err != nil {
				t.Fatalf("%s limits rejected: %v", name, err)
			}
		})
	}
	belowMin := map[string]any{
		"reservation_ttl_seconds": 0, "max_reservations": 0, "max_reservations_per_peer": 0,
		"max_reservations_per_ip": 0, "max_circuits_per_peer": 0, "circuit_duration_seconds": 0,
		"circuit_bytes": 0, "buffer_size": 511, "max_streams": 0, "max_connections": 0,
		"max_memory_bytes": (1 << 20) - 1,
	}
	aboveMax := map[string]any{
		"reservation_ttl_seconds": 604801, "max_reservations": 4097, "max_reservations_per_peer": 65,
		"max_reservations_per_ip": 4097, "max_circuits_per_peer": 257, "circuit_duration_seconds": 86401,
		"circuit_bytes": (1 << 30) + 1, "buffer_size": 65537, "max_streams": 65537, "max_connections": 65537,
		"max_memory_bytes": (8 << 30) + 1,
	}
	for name, limits := range map[string]map[string]any{"below": belowMin, "above": aboveMax} {
		for key, value := range limits {
			t.Run(name+" "+key, func(t *testing.T) {
				m := baseConfig(t)
				m["limits"] = map[string]any{key: value}
				_, err := Load(writeJSON(t, configDir(t), m))
				if err == nil || !strings.Contains(err.Error(), "out of range") {
					t.Fatalf("limit %s=%v error = %v", key, value, err)
				}
			})
		}
	}
	for _, bad := range []any{"1", true, nil, 1.5, map[string]any{}} {
		m := baseConfig(t)
		m["limits"] = map[string]any{"max_streams": bad}
		_, err := Load(writeJSON(t, configDir(t), m))
		if err == nil || !strings.Contains(err.Error(), "must be an integer") {
			t.Fatalf("non-integer limit %v error = %v", bad, err)
		}
	}
	badLimits := baseConfig(t)
	badLimits["limits"] = []any{}
	if _, err := Load(writeJSON(t, configDir(t), badLimits)); err == nil || !strings.Contains(err.Error(), "limits must be an object") {
		t.Fatalf("array limits error = %v", err)
	}
}

func TestAddressBoundaryVariants(t *testing.T) {
	valid := []map[string]any{
		{"listen": "/ip4/127.0.0.2/tcp/1/ws"},
		{"listen": "/ip4/127.0.0.1/tcp/65535/ws"},
		{"listen": "/ip6/::1/tcp/1/ws"},
		{"announce": "/dns4/relay.p04.example/tcp/443/tls/ws"},
		{"announce": "/dns6/relay.p04.example/tcp/443/tls/ws"},
		{"announce": "/dns/RELAY.P04.EXAMPLE/tcp/443/tls/ws"},
		{"announce": "/dns/" + strings.Repeat("a.", 123) + "example/tcp/443/tls/ws"},
		{"announce": "/dns/relay.example/tcp/443/tls/ws"},
		{"management_listen": "[::1]:4101"},
		{"management_listen": "127.0.0.2:1"},
		{"management_listen": "127.0.0.1:65535"},
	}
	for _, override := range valid {
		m := baseConfig(t)
		for k, v := range override {
			m[k] = v
		}
		if _, err := Load(writeJSON(t, configDir(t), m)); err != nil {
			t.Fatalf("valid override %v rejected: %v", override, err)
		}
	}
	invalid := []map[string]any{
		{"listen": "/ip4/127.0.0.1/tcp/65536/ws"},
		{"listen": "/ip4/127.0.0.1/udp/4001/ws"},
		{"listen": "/ip4/127.0.0.1/ws/tcp/4001"},
		{"announce": "/dns/relay.p04.example/tcp/442/tls/ws"},
		{"announce": "/dns/relay.p04.example/tcp/444/tls/ws"},
		{"announce": "/dns/relay.p04.example/tcp/443/ws/tls"},
		{"announce": "/dns/relay.p04.example./tcp/443/tls/ws"},
		{"announce": "/dns/relay..p04.example/tcp/443/tls/ws"},
		{"announce": "/dns/bad-.p04.example/tcp/443/tls/ws"},
		{"announce": "/dns/" + strings.Repeat("a", 64) + ".p04.example/tcp/443/tls/ws"},
		{"announce": "/dns/" + strings.Repeat("a.", 127) + "example/tcp/443/tls/ws"},
		{"announce": "/dns/relay.home.arpa/tcp/443/tls/ws"},
		{"announce": "/dns/relay.internal/tcp/443/tls/ws"},
		{"announce": "/dns/relay.p04.example/tcp/443/tls/p2p/" + testPeerID(t)},
		{"announce": "/dns/relay.p04.example/tcp/443/ws/ws"},
		{"announce": "not/a/multiaddr"},
		{"management_listen": "127.0.0.1:65536"},
		{"management_listen": "127.0.0.1:1x"},
		{"management_listen": "::1:4101"},
		{"management_listen": ":4101"},
		{"management_listen": "127.0.0.1:"},
	}
	for _, override := range invalid {
		m := baseConfig(t)
		for k, v := range override {
			m[k] = v
		}
		if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
			t.Fatalf("invalid override %v accepted", override)
		}
	}
}

func TestAnnounceRejectsIPNumericHostsAndSpecialDomains(t *testing.T) {
	valid := []string{
		"/dns/relay.p04.example/tcp/443/tls/ws",
		"/dns4/relay.p04.example/tcp/443/tls/ws",
		"/dns6/relay.p04.example/tcp/443/tls/ws",
		"/dns4/relay.example/tcp/443/tls/ws",
		"/dns4/RELAY.P04.EXAMPLE/tcp/443/tls/ws",
		"/dns4/relay123.p04.example/tcp/443/tls/ws",
		"/dns4/a1-brand.p04.example/tcp/443/tls/ws",
	}
	for _, announce := range valid {
		m := baseConfig(t)
		m["announce"] = announce
		if _, err := Load(writeJSON(t, configDir(t), m)); err != nil {
			t.Fatalf("valid announce %s rejected: %v", announce, err)
		}
	}
	invalid := []string{
		"/dns/127.0.0.1/tcp/443/tls/ws",
		"/dns4/127.0.0.1/tcp/443/tls/ws",
		"/dns6/127.0.0.1/tcp/443/tls/ws",
		"/dns/192.168.1.10/tcp/443/tls/ws",
		"/dns/8.8.8.8/tcp/443/tls/ws",
		"/dns/127.1/tcp/443/tls/ws",
		"/dns/192.168.1/tcp/443/tls/ws",
		"/dns/2130706433/tcp/443/tls/ws",
		"/dns/0177.0.0.1/tcp/443/tls/ws",
		"/dns/relay.123/tcp/443/tls/ws",
		"/dns/relay.0/tcp/443/tls/ws",
		"/dns/relay.p04.example./tcp/443/tls/ws",
		"/dns4/relay.local/tcp/443/tls/ws",
		"/dns4/RELAY.LOCAL/tcp/443/tls/ws",
		"/dns4/relay.local./tcp/443/tls/ws",
		"/dns4/relay.localhost/tcp/443/tls/ws",
		"/dns/relay.localhost/tcp/443/tls/ws",
		"/dns4/relay.test/tcp/443/tls/ws",
		"/dns4/relay.invalid/tcp/443/tls/ws",
		"/dns4/relay.home.arpa/tcp/443/tls/ws",
		"/dns/relay.home.arpa/tcp/443/tls/ws",
		"/dns4/relay.internal/tcp/443/tls/ws",
		"/dns/relay.onion/tcp/443/tls/ws",
		"/dns4/relay.alt/tcp/443/tls/ws",
		"/dns6/RELAY.ONION/tcp/443/tls/ws",
		"/dns/RELAY.ALT/tcp/443/tls/ws",
		"/dns/relay.deep.onion/tcp/443/tls/ws",
		"/dns/relay.deep.alt/tcp/443/tls/ws",
		"/dns6/::1/tcp/443/tls/ws",
	}
	for _, announce := range invalid {
		m := baseConfig(t)
		m["announce"] = announce
		if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
			t.Fatalf("invalid announce %s accepted", announce)
		}
	}
}

func TestAnnounceValidationDoesNotResolveDNS(t *testing.T) {
	m := baseConfig(t)
	m["announce"] = "/dns4/relay.unresolvable-placeholder.example/tcp/443/tls/ws"
	if _, err := Load(writeJSON(t, configDir(t), m)); err != nil {
		t.Fatalf("syntactic public DNS name required external resolution: %v", err)
	}
}

func TestDNSHostValidationHelpers(t *testing.T) {
	if isAllDigits("") || !isAllDigits("0") || !isAllDigits("9") || !isAllDigits("0123456789") || isAllDigits("1a") || isAllDigits("a1") {
		t.Fatal("isAllDigits predicate boundary mismatch")
	}
	if !invalidTLD("9") || !invalidTLD("local") || !invalidTLD("onion") || !invalidTLD("alt") || invalidTLD("example") || invalidTLD("com") {
		t.Fatal("invalidTLD predicate boundary mismatch")
	}
	m := baseConfig(t)
	m["announce"] = "/dns/relay.9/tcp/443/tls/ws"
	if _, err := Load(writeJSON(t, configDir(t), m)); err == nil {
		t.Fatal("numeric final label 9 accepted")
	}
}

func TestConfigErrorsDoNotEchoFieldNames(t *testing.T) {
	marker := "p04-unit-field-name-marker"
	peerA := testPeerID(t)
	base := fmt.Sprintf(`"listen":"/ip4/127.0.0.1/tcp/4001/ws","announce":"%s","key_file":"/tmp/k","management_listen":"127.0.0.1:4101","allowed_peers":["%s"]`, placeholderAnnounce, peerA)
	cases := []struct {
		name string
		body string
		want string
	}{
		{"unknown top-level field", "{" + base + fmt.Sprintf(`,"%s":1}`, marker), "unknown config field"},
		{"unknown limits field", "{" + base + fmt.Sprintf(`,"limits":{"%s":1}}`, marker), "unknown config field"},
		{"duplicate top-level field", "{" + base + fmt.Sprintf(`,"%s":1,"%s":2}`, marker, marker), "duplicate config field"},
		{"duplicate nested field", "{" + base + fmt.Sprintf(`,"limits":{"max_streams":4,"max_streams":5,"%s":1}}`, marker), "duplicate config field"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := configDir(t)
			_, err := Load(writeRaw(t, dir, tc.body))
			if err == nil || err.Error() != tc.want {
				t.Fatalf("Load(%s) error = %v, want %q", tc.name, err, tc.want)
			}
			if strings.Contains(err.Error(), marker) {
				t.Fatalf("Load(%s) echoed user field name: %v", tc.name, err)
			}
		})
	}
}
