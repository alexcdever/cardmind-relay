package relay_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

func assertHealthzIdentity(t *testing.T, healthURL, wantPeerID string) {
	t.Helper()
	waitHealthz(t, healthURL, 10*time.Second)
	status, body := httpGetStatus(t, healthURL)
	if status != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", status)
	}
	var health struct {
		Status string `json:"status"`
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal([]byte(body), &health); err != nil {
		t.Fatalf("healthz body %q: %v", body, err)
	}
	if health.Status != "ok" || health.PeerID != wantPeerID {
		t.Fatalf("healthz = %+v, want status ok peer_id %s", health, wantPeerID)
	}
}

// TestIdentityFixtureSetsRequestedModeRegardlessOfUmask 锁死夹具契约：身份文件夹具落盘的权限
// 必须等于调用方要求的权限，与当前 umask 无关。os.WriteFile 的权限会被 umask 屏蔽，
// 夹具若不显式 chmod，「权限过宽」用例的前提就不成立。
func TestIdentityFixtureSetsRequestedModeRegardlessOfUmask(t *testing.T) {
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })

	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod identity dir: %v", err)
	}
	path := filepath.Join(dir, "identity.key")
	writeIdentityFileWithMode(t, path, []byte("fixture"), 0o644)
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Fatalf("fixture wrote %s with mode %04o, want 0644: 夹具没把权限设成要求的值", path, got)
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

	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfig(t, dir, wsPort, mgmtPort, keyPath, []string{validPeerString(t)})
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort)
	first := startServe(t, bin, cfgPath)
	firstID := strings.TrimSpace(first.waitLine(t, "peer_id=", 8*time.Second))
	if firstID != id.String() {
		t.Fatalf("serve peer_id = %q, want %q", firstID, id)
	}
	assertHealthzIdentity(t, healthURL, id.String())
	firstCode := first.stop(t)
	if firstCode != 0 {
		t.Fatalf("first serve exit = %d, want 0; stderr=%q", firstCode, first.stderr.String())
	}
	second := startServe(t, bin, cfgPath)
	secondID := strings.TrimSpace(second.waitLine(t, "peer_id=", 8*time.Second))
	if secondID != firstID {
		t.Fatalf("restarted serve peer_id = %q, want %q", secondID, firstID)
	}
	assertHealthzIdentity(t, healthURL, id.String())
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

func TestIdentityServeRejectsTamperedKeyAndRestartsWithValidKey(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	stdout, stderr, code := runCLI(t, bin, "init", "-key", keyPath)
	if code != 0 {
		t.Fatalf("init exit = %d, stdout=%q stderr=%q", code, stdout, stderr)
	}
	peerID := strings.TrimSpace(stdout)
	original, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	if len(original) < 8 {
		t.Fatalf("serialized identity too short: %d bytes", len(original))
	}
	cfgPath := writeStrictConfig(t, dir, freeLoopbackPort(t), freeLoopbackPort(t), keyPath, []string{validPeerString(t)})

	tampered := []struct {
		name  string
		index int
	}{
		{"seed byte 5", 5},
		{"embedded public key last byte", len(original) - 1},
	}
	for _, tc := range tampered {
		t.Run(tc.name, func(t *testing.T) {
			data := append([]byte(nil), original...)
			data[tc.index] ^= 1
			if err := os.WriteFile(keyPath, data, 0o600); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(keyPath, original, 0o600); err != nil {
					t.Errorf("restore key: %v", err)
				}
			}()
			stdout, stderr, code, timedOut := boundedCLI(t, bin, 3*time.Second, "serve", "-config", cfgPath)
			if timedOut {
				t.Fatalf("serve kept running for tampered identity (%s)", tc.name)
			}
			if code <= 0 {
				t.Fatalf("serve exit for tampered identity (%s) = %d, want normal non-zero exit; stdout=%q stderr=%q", tc.name, code, stdout, stderr)
			}
			if strings.Contains(stdout, "peer_id=") {
				t.Fatalf("serve printed peer_id for tampered identity (%s): %q", tc.name, stdout)
			}
			assertNoKeyLeak(t, original, stdout, stderr)
			assertNoKeyLeak(t, data, stdout, stderr)
		})
	}

	if err := os.WriteFile(keyPath, original, 0o600); err != nil {
		t.Fatalf("restore original key: %v", err)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		proc := startServe(t, bin, cfgPath)
		got := strings.TrimSpace(proc.waitLine(t, "peer_id=", 8*time.Second))
		if got != peerID {
			t.Fatalf("serve attempt %d peer_id = %q, want %q", attempt, got, peerID)
		}
		if code := proc.stop(t); code != 0 {
			t.Fatalf("serve attempt %d exit = %d, want 0; stderr=%q", attempt, code, proc.stderr.String())
		}
	}
}
