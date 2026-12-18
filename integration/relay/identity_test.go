package relay_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func writeTestConfig(t *testing.T, dir, keyPath string) string {
	t.Helper()
	cfgPath := filepath.Join(dir, "relay.json")
	body := `{"listen":"/ip4/127.0.0.1/tcp/44201/ws","announce":"/dns/relay.p04.example/tcp/443/tls/ws","key_file":"` + keyPath + `","management_listen":"127.0.0.1:44202","allowed_peers":["` + validPeerString(t) + `"]}`
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return cfgPath
}

func assertNoKeyLeak(t *testing.T, keyData []byte, outputs ...string) {
	t.Helper()
	needles := [][]byte{
		keyData,
		[]byte(hex.EncodeToString(keyData)),
		[]byte(base64.StdEncoding.EncodeToString(keyData)),
	}
	for _, out := range outputs {
		for _, needle := range needles {
			if len(needle) > 0 && bytes.Contains([]byte(out), needle) {
				t.Fatal("output leaked private key material")
			}
		}
	}
}

func TestIdentityInitAndServiceRestart(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod identity dir: %v", err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	stdout, stderr, code := runCLI(t, bin, "init", "-key", keyPath)
	if code != 0 {
		t.Fatalf("init exit = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	idText := strings.TrimSuffix(stdout, "\n")
	if strings.Contains(idText, "\n") || strings.TrimSpace(idText) != idText {
		t.Fatalf("init stdout not a single peer ID line: %q", stdout)
	}
	id, err := peer.Decode(idText)
	if err != nil {
		t.Fatalf("decode peer ID %q: %v", idText, err)
	}
	info, err := os.Lstat(keyPath)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode = %v, want regular 0600", info.Mode())
	}
	dirInfo, err := os.Lstat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}
	if dirInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("identity dir permissions too open: %v", dirInfo.Mode().Perm())
	}
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	priv, err := crypto.UnmarshalPrivateKey(keyData)
	if err != nil {
		t.Fatalf("unmarshal key: %v", err)
	}
	if priv.Type() != crypto.Ed25519 {
		t.Fatalf("key type = %v, want Ed25519", priv.Type())
	}
	derived, err := peer.IDFromPublicKey(priv.GetPublic())
	if err != nil {
		t.Fatalf("derive peer ID: %v", err)
	}
	if derived != id {
		t.Fatalf("derived peer ID = %s, printed = %s", derived, id)
	}
	if stdout != id.String()+"\n" {
		t.Fatalf("init stdout = %q, want only public peer ID", stdout)
	}
	assertNoKeyLeak(t, keyData, stdout, stderr)

	before := append([]byte(nil), keyData...)
	stdout2, stderr2, code2 := runCLI(t, bin, "init", "-key", keyPath)
	if code2 == 0 {
		t.Fatalf("second init succeeded: stdout=%q", stdout2)
	}
	after, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key after second init: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("second init overwrote identity file")
	}
	assertNoKeyLeak(t, keyData, stdout2, stderr2)

	cfgPath := writeTestConfig(t, dir, keyPath)
	first := startServe(t, bin, cfgPath)
	firstID := strings.TrimSpace(first.waitLine(t, "peer_id=", 8*time.Second))
	if firstID != id.String() {
		t.Fatalf("serve peer_id = %q, want %q", firstID, id)
	}
	firstCode := first.stop(t)
	if firstCode != 0 {
		t.Fatalf("first serve exit = %d, want 0; stderr=%q", firstCode, first.stderr.String())
	}
	second := startServe(t, bin, cfgPath)
	secondID := strings.TrimSpace(second.waitLine(t, "peer_id=", 8*time.Second))
	if secondID != firstID {
		t.Fatalf("restarted serve peer_id = %q, want %q", secondID, firstID)
	}
	secondCode := second.stop(t)
	if secondCode != 0 {
		t.Fatalf("second serve exit = %d, want 0; stderr=%q", secondCode, second.stderr.String())
	}
	assertNoKeyLeak(t, keyData, first.stdout.String(), first.stderr.String(), second.stdout.String(), second.stderr.String())
}

func TestIdentityServeRejectsUnsafeCredentials(t *testing.T) {
	bin := relayBinary(t)
	validPriv, _, err := crypto.GenerateKeyPair(crypto.Ed25519, 0)
	if err != nil {
		t.Fatalf("generate ed25519: %v", err)
	}
	validKey, err := crypto.MarshalPrivateKey(validPriv)
	if err != nil {
		t.Fatalf("marshal ed25519: %v", err)
	}
	secpPriv, _, err := crypto.GenerateKeyPair(crypto.Secp256k1, 0)
	if err != nil {
		t.Fatalf("generate secp256k1: %v", err)
	}
	secpKey, err := crypto.MarshalPrivateKey(secpPriv)
	if err != nil {
		t.Fatalf("marshal secp256k1: %v", err)
	}

	cases := []struct {
		name  string
		keys  [][]byte
		setup func(t *testing.T, dir string) string
	}{
		{
			name: "missing",
			keys: [][]byte{validKey},
			setup: func(t *testing.T, dir string) string {
				return filepath.Join(dir, "missing.key")
			},
		},
		{
			name: "bad permissions",
			keys: [][]byte{validKey},
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "identity.key")
				if err := os.WriteFile(p, validKey, 0o644); err != nil {
					t.Fatal(err)
				}
				return p
			},
		},
		{
			name: "symlink",
			keys: [][]byte{validKey},
			setup: func(t *testing.T, dir string) string {
				targetDir := t.TempDir()
				_ = os.Chmod(targetDir, 0o700)
				target := filepath.Join(targetDir, "target.key")
				if err := os.WriteFile(target, validKey, 0o600); err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(dir, "identity.key")
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
				return p
			},
		},
		{
			name: "invalid content",
			keys: [][]byte{[]byte("synthetic bad identity")},
			setup: func(t *testing.T, dir string) string {
				body := []byte("synthetic bad identity")
				p := filepath.Join(dir, "identity.key")
				if err := os.WriteFile(p, body, 0o600); err != nil {
					t.Fatal(err)
				}
				return p
			},
		},
		{
			name: "non ed25519",
			keys: [][]byte{secpKey},
			setup: func(t *testing.T, dir string) string {
				p := filepath.Join(dir, "identity.key")
				if err := os.WriteFile(p, secpKey, 0o600); err != nil {
					t.Fatal(err)
				}
				return p
			},
		},
		{
			name: "unsafe parent dir",
			keys: [][]byte{validKey},
			setup: func(t *testing.T, dir string) string {
				if err := os.Chmod(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				p := filepath.Join(dir, "identity.key")
				if err := os.WriteFile(p, validKey, 0o600); err != nil {
					t.Fatal(err)
				}
				return p
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			keyPath := tc.setup(t, dir)
			cfgPath := writeTestConfig(t, dir, keyPath)
			stdout, stderr, code := runCLI(t, bin, "serve", "-config", cfgPath)
			if code == 0 {
				t.Fatalf("serve with %s identity exited 0, want refusal", tc.name)
			}
			if strings.Contains(stdout, "peer_id=") {
				t.Fatalf("serve printed peer_id for rejected identity: %q", stdout)
			}
			for _, k := range tc.keys {
				assertNoKeyLeak(t, k, stdout, stderr)
			}
		})
	}
}
