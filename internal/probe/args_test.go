package probe

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func makeTestKey(t *testing.T, name string) (string, peer.ID) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	id, err := identity.Init(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, id
}

func validEndpointArgs(t *testing.T, role string) (EndpointArgs, string, peer.ID, string, peer.ID) {
	t.Helper()
	localKey, localID := makeTestKey(t, "local.key")
	_, peerID := makeTestKey(t, "peer.key")
	_, relayID := makeTestKey(t, "relay.key")
	relay := "/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID.String()
	args := EndpointArgs{
		Role:       role,
		KeyPath:    localKey,
		RelayRaw:   relay,
		PeerRaw:    peerID.String(),
		TimeoutRaw: "5s",
		Bytes:      DefaultBytes,
	}
	return args, localKey, localID, relay, relayID
}

func TestValidateEndpointAcceptsValidArgs(t *testing.T) {
	for _, role := range []string{"listen", "dial"} {
		t.Run(role, func(t *testing.T) {
			args, _, localID, relay, relayID := validEndpointArgs(t, role)
			cfg, cliErr := ValidateEndpoint(args)
			if cliErr != nil {
				t.Fatalf("ValidateEndpoint: %v", cliErr)
			}
			if cfg.Role != role || cfg.ID.ID != localID || cfg.Relay.RelayID != relayID || cfg.PeerID.String() == "" {
				t.Fatalf("cfg = %+v", cfg)
			}
			if cfg.Relay.Base.String() != strings.TrimSuffix(relay, "/p2p/"+relayID.String()) {
				t.Fatalf("relay base = %s", cfg.Relay.Base)
			}
			if cfg.Timeout != 5*time.Second || cfg.CAPool != nil {
				t.Fatalf("timeout/ca = %v/%v", cfg.Timeout, cfg.CAPool)
			}
		})
	}
	t.Run("valid ca and bounds", func(t *testing.T) {
		args, _, _, _, _ := validEndpointArgs(t, "dial")
		args.TimeoutRaw = "1s"
		args.Bytes = MinBytes
		args.CAPath = writeCAPEM(t)
		cfg, cliErr := ValidateEndpoint(args)
		if cliErr != nil || cfg.CAPool == nil || cfg.Timeout != time.Second || cfg.Bytes != MinBytes {
			t.Fatalf("min bounds cfg=%+v err=%v", cfg, cliErr)
		}
		args.TimeoutRaw = "300s"
		args.Bytes = MaxBytes
		cfg, cliErr = ValidateEndpoint(args)
		if cliErr != nil || cfg.Timeout != 300*time.Second || cfg.Bytes != MaxBytes {
			t.Fatalf("max bounds cfg=%+v err=%v", cfg, cliErr)
		}
	})
	t.Run("listen ignores bytes range", func(t *testing.T) {
		args, _, _, _, _ := validEndpointArgs(t, "listen")
		args.Bytes = -1
		if _, cliErr := ValidateEndpoint(args); cliErr != nil {
			t.Fatalf("listen rejected out-of-range bytes: %v", cliErr)
		}
	})
}

func writeCAPEM(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(path, testPEMCert(t), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestValidateEndpointRejections(t *testing.T) {
	argsBase, _, localID, relay, relayID := validEndpointArgs(t, "dial")
	otherKey, otherID := makeTestKey(t, "other.key")
	if err := os.WriteFile(filepath.Join(filepath.Dir(otherKey), "bad.pem"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	badCA := filepath.Join(filepath.Dir(otherKey), "bad.pem")
	missingCA := filepath.Join(filepath.Dir(otherKey), "missing.pem")
	openFile := filepath.Join(filepath.Dir(otherKey), "open.key")
	priv, _, _ := crypto.GenerateEd25519Key(rand.Reader)
	raw, _ := crypto.MarshalPrivateKey(priv)
	if err := os.WriteFile(openFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(openFile, 0o644); err != nil {
		t.Fatal(err)
	}
	relayConflictSelf := "/dns/relay.example.com/tcp/443/tls/ws/p2p/" + localID.String()
	relayConflictPeer := "/dns/relay.example.com/tcp/443/tls/ws/p2p/" + argsBase.PeerRaw
	cases := []struct {
		name     string
		role     string
		mutate   func(a *EndpointArgs)
		wantCode int
		wantMsg  string
	}{
		{"missing key", "dial", func(a *EndpointArgs) { a.KeyPath = "" }, 2, "usage"},
		{"relative key", "dial", func(a *EndpointArgs) { a.KeyPath = "relative.key" }, 2, "usage"},
		{"missing relay", "dial", func(a *EndpointArgs) { a.RelayRaw = "" }, 2, "usage"},
		{"missing peer", "dial", func(a *EndpointArgs) { a.PeerRaw = "" }, 2, "usage"},
		{"missing timeout", "dial", func(a *EndpointArgs) { a.TimeoutRaw = "" }, 2, "usage"},
		{"timeout malformed", "dial", func(a *EndpointArgs) { a.TimeoutRaw = "bogus" }, 2, "invalid -timeout"},
		{"timeout below min", "dial", func(a *EndpointArgs) { a.TimeoutRaw = "999ms" }, 2, "invalid -timeout"},
		{"timeout above max", "dial", func(a *EndpointArgs) { a.TimeoutRaw = "301s" }, 2, "invalid -timeout"},
		{"bytes below min", "dial", func(a *EndpointArgs) { a.Bytes = MinBytes - 1 }, 2, "invalid -bytes"},
		{"bytes above max", "dial", func(a *EndpointArgs) { a.Bytes = MaxBytes + 1 }, 2, "invalid -bytes"},
		{"bad ca missing", "dial", func(a *EndpointArgs) { a.CAPath = missingCA }, 2, "invalid -ca"},
		{"bad ca pem", "dial", func(a *EndpointArgs) { a.CAPath = badCA }, 2, "invalid -ca"},
		{"bad relay", "dial", func(a *EndpointArgs) { a.RelayRaw = "/ip4/127.0.0.1/tcp/1/ws/p2p/" + relayID.String() }, 2, "invalid -relay"},
		{"bad peer", "dial", func(a *EndpointArgs) { a.PeerRaw = "not-a-peer" }, 2, "invalid -peer"},
		{"key missing file", "dial", func(a *EndpointArgs) { a.KeyPath = filepath.Join(filepath.Dir(otherKey), "missing.key") }, 1, "dial:"},
		{"key open perms", "dial", func(a *EndpointArgs) { a.KeyPath = openFile }, 1, "dial:"},
		{"peer equals local", "dial", func(a *EndpointArgs) { a.PeerRaw = localID.String() }, 2, "must differ"},
		{"relay equals local", "dial", func(a *EndpointArgs) { a.RelayRaw = relayConflictSelf }, 2, "must differ"},
		{"relay equals peer", "dial", func(a *EndpointArgs) { a.RelayRaw = relayConflictPeer }, 2, "must differ"},
		{"listen key missing file", "listen", func(a *EndpointArgs) { a.KeyPath = filepath.Join(filepath.Dir(otherKey), "missing.key") }, 1, "listen:"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := argsBase
			args.Role = tc.role
			tc.mutate(&args)
			_, cliErr := ValidateEndpoint(args)
			if cliErr == nil {
				t.Fatalf("ValidateEndpoint accepted %s", tc.name)
			}
			if cliErr.Code != tc.wantCode || !strings.Contains(cliErr.Message, tc.wantMsg) {
				t.Fatalf("cliErr = %+v, want code %d msg %q", cliErr, tc.wantCode, tc.wantMsg)
			}
			if cliErr.Error() != cliErr.Message {
				t.Fatalf("Error() = %q, Message = %q", cliErr.Error(), cliErr.Message)
			}
		})
	}
	_ = relay
	_ = otherID
}

func TestArgParserHelpers(t *testing.T) {
	timeout, cliErr := parseTimeoutArg("0s")
	if cliErr == nil || timeout != 0 {
		t.Fatalf("parseTimeoutArg error result = %v, %v", timeout, cliErr)
	}
	timeout, cliErr = parseTimeoutArg("2s")
	if cliErr != nil || timeout != 2*time.Second {
		t.Fatalf("parseTimeoutArg valid = %v, %v", timeout, cliErr)
	}
	if id, err := parsePeerArg(""); err == nil || id != "" {
		t.Fatalf("parsePeerArg empty = %q, %v", id, err)
	}
	if _, err := parsePeerArg("not-a-peer"); err == nil {
		t.Fatal("parsePeerArg accepted malformed peer")
	}
	if _, err := parseRelayArg("/dns/relay.example.com/tcp/443/ws/p2p/x"); err == nil {
		t.Fatal("parseRelayArg accepted invalid relay")
	}
}

func TestValidKeyPath(t *testing.T) {
	cases := map[string]bool{
		"":             false,
		"relative.key": false,
		"/a/./b.key":   false,
		"/":            false,
		"/a/b.key":     true,
	}
	for path, want := range cases {
		if got := ValidKeyPath(path); got != want {
			t.Fatalf("ValidKeyPath(%q) = %v, want %v", path, got, want)
		}
	}
}
