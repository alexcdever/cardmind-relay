package relay_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func boundedCLI(t *testing.T, bin string, timeout time.Duration, args ...string) (string, string, int, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return stdout.String(), stderr.String(), -1, true
	}
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run bounded command: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), code, false
}

func validPeerString(t *testing.T) string {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func TestStrictConfigFailsClosed(t *testing.T) {
	bin := relayBinary(t)
	baseDir := t.TempDir()
	if err := os.Chmod(baseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(baseDir, "identity.key")
	if _, stderr, code := runCLI(t, bin, "init", "-key", keyPath); code != 0 {
		t.Fatalf("init failed: %d %s", code, stderr)
	}
	peerA := validPeerString(t)
	valid := fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)
	secret := "p04-integration-secret-marker"

	type tc struct {
		name string
		body string
		path string
	}
	write := func(body string) string {
		p := filepath.Join(baseDir, "relay.json")
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cases := []tc{
		{name: "missing config file", path: filepath.Join(baseDir, "missing.json")},
		{name: "relative config path", path: "relay.json"},
		{name: "old enforced toml", body: "[auth]\nauth_service_url = \"http://127.0.0.1:8930\"\nsession_signing_key = \"" + secret + "\"\n"},
		{name: "old enforced json", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q],"auth":{"auth_service_url":"http://127.0.0.1:8930","session_signing_key":"%s"}}`, keyPath, peerA, secret)},
		{name: "unknown field with secret", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q],"secret_field":"%s"}`, keyPath, peerA, secret)},
		{name: "license field is not config", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q],"license":{"verify_key":"%s"}}`, keyPath, peerA, secret)},
		{name: "duplicate key with secret", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q],"extra":"%s"}`, keyPath, peerA, secret)},
		{name: "unknown nested field", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q],"limits":{"bogus":"%s"}}`, keyPath, peerA, secret)},
		{name: "trailing data", body: valid + " trailing"},
		{name: "missing listen", body: fmt.Sprintf(`{"announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "missing allowed peers", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102"}`, keyPath)},
		{name: "non loopback listen", body: fmt.Sprintf(`{"listen":"/ip4/0.0.0.0/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "bad listen port zero", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/0/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "announce not dns", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/ip4/203.0.113.1/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "announce wrong port", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/80/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "announce missing tls", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "announce loopback host", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/localhost/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "management non loopback", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"0.0.0.0:43102","allowed_peers":[%q]}`, keyPath, peerA)},
		{name: "empty allowed peers", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[]}`, keyPath)},
		{name: "invalid peer id", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":["bad-peer"]}`, keyPath)},
		{name: "duplicate peer id", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q,%q]}`, keyPath, peerA, peerA)},
		{name: "relative key file", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":"identity.key","management_listen":"127.0.0.1:43102","allowed_peers":[%q]}`, peerA)},
		{name: "zero limit", body: fmt.Sprintf(`{"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q],"limits":{"circuit_bytes":0}}`, keyPath, peerA)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfgPath := c.path
			if c.body != "" {
				cfgPath = write(c.body)
			}
			stdout, stderr, code, timedOut := boundedCLI(t, bin, 2*time.Second, "serve", "-config", cfgPath)
			if timedOut {
				t.Fatalf("serve did not fail closed for %s", c.name)
			}
			if code == 0 {
				t.Fatalf("serve exited 0 for %s", c.name)
			}
			if strings.Contains(stdout, "peer_id=") {
				t.Fatalf("serve started for %s: %q", c.name, stdout)
			}
			if strings.Contains(stdout, secret) || strings.Contains(stderr, secret) {
				t.Fatalf("serve output leaked config secret for %s", c.name)
			}
		})
	}
}

func TestStrictConfigErrorsDoNotEchoFieldNames(t *testing.T) {
	bin := relayBinary(t)
	baseDir := t.TempDir()
	if err := os.Chmod(baseDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(baseDir, "identity.key")
	if _, stderr, code := runCLI(t, bin, "init", "-key", keyPath); code != 0 {
		t.Fatalf("init failed: %d %s", code, stderr)
	}
	peerA := validPeerString(t)
	marker := "p04-field-name-secret-marker-8f2c"
	base := fmt.Sprintf(`"listen":"/ip4/127.0.0.1/tcp/43101/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":%q,"management_listen":"127.0.0.1:43102","allowed_peers":[%q]`, keyPath, peerA)
	cases := []struct {
		name string
		body string
	}{
		{"unknown top-level field", "{" + base + fmt.Sprintf(`,"%s":"synthetic-value"}`, marker)},
		{"unknown limits field", "{" + base + fmt.Sprintf(`,"limits":{"%s":1}}`, marker)},
		{"duplicate field", "{" + base + fmt.Sprintf(`,"%s":1,"%s":2}`, marker, marker)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath := filepath.Join(baseDir, "relay.json")
			if err := os.WriteFile(cfgPath, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code, timedOut := boundedCLI(t, bin, 2*time.Second, "serve", "-config", cfgPath)
			if timedOut || code <= 0 {
				t.Fatalf("serve did not actively reject %s: code=%d timedOut=%v stdout=%q stderr=%q", tc.name, code, timedOut, stdout, stderr)
			}
			if strings.Contains(stdout, "peer_id=") {
				t.Fatalf("serve started for %s: %q", tc.name, stdout)
			}
			if strings.Contains(stdout, marker) || strings.Contains(stderr, marker) {
				t.Fatalf("serve output echoed user field name for %s: stdout=%q stderr=%q", tc.name, stdout, stderr)
			}
		})
	}
}
