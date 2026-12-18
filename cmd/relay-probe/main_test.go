package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/libp2p/go-libp2p/core/peer"
)

func runForTest(args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
}

func TestCliArgsDropsProgramName(t *testing.T) {
	old := os.Args
	os.Args = []string{"relay-probe", "keygen", "-key", "/abs/key"}
	defer func() { os.Args = old }()
	got := cliArgs()
	if len(got) != 3 || got[0] != "keygen" || got[1] != "-key" || got[2] != "/abs/key" {
		t.Fatalf("cliArgs = %v", got)
	}
}

func TestRunUsageAndUnknownCommands(t *testing.T) {
	cases := [][]string{
		nil,
		{},
		{"bogus"},
		{"keygen", "-unknown"},
	}
	for _, args := range cases {
		stdout, stderr, code := runForTest(args...)
		if code != 2 {
			t.Fatalf("run(%v) = %d, want 2; stderr=%q", args, code, stderr)
		}
		if stdout != "" {
			t.Fatalf("run(%v) wrote stdout %q", args, stdout)
		}
		if stderr == "" {
			t.Fatalf("run(%v) wrote no usage/error", args)
		}
	}
}

func TestRunKeygenArgumentValidation(t *testing.T) {
	base := t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		args []string
	}{
		{"missing key", []string{"keygen"}},
		{"empty key", []string{"keygen", "-key", ""}},
		{"extra positional", []string{"keygen", "-key", filepath.Join(base, "a.key"), "extra"}},
		{"relative key", []string{"keygen", "-key", "relative.key"}},
		{"dirty key", []string{"keygen", "-key", base + "/./dirty.key"}},
		{"root key", []string{"keygen", "-key", "/"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runForTest(tc.args...)
			if code != 2 {
				t.Fatalf("code = %d, want 2; stderr=%q", code, stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q, want empty", stdout)
			}
			if stderr == "" {
				t.Fatal("expected usage on stderr")
			}
		})
	}
}

func TestRunKeygenCreatesIdentityAndRejectsExisting(t *testing.T) {
	base := t.TempDir()
	if err := os.Chmod(base, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(base, "probe.key")
	stdout, stderr, code := runForTest("keygen", "-key", keyPath)
	if code != 0 {
		t.Fatalf("keygen code = %d, stderr=%q", code, stderr)
	}
	idText := strings.TrimSuffix(stdout, "\n")
	if _, err := peer.Decode(idText); err != nil {
		t.Fatalf("peer ID %q invalid: %v", idText, err)
	}
	info, err := os.Lstat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %v, want regular 0600", info.Mode())
	}
	before, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = runForTest("keygen", "-key", keyPath)
	if code != 1 {
		t.Fatalf("second keygen code = %d, want 1", code)
	}
	if stdout != "" {
		t.Fatalf("second keygen stdout = %q", stdout)
	}
	if stderr == "" {
		t.Fatal("second keygen wrote no error")
	}
	after, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("second keygen changed key file")
	}
}

func TestRunKeygenRejectsInsecureDirectory(t *testing.T) {
	base := t.TempDir()
	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(open, 0o700) })
	keyPath := filepath.Join(open, "probe.key")
	stdout, stderr, code := runForTest("keygen", "-key", keyPath)
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if stdout != "" || stderr == "" {
		t.Fatalf("stdout=%q stderr=%q", stdout, stderr)
	}
	if _, err := os.Lstat(keyPath); !os.IsNotExist(err) {
		t.Fatalf("insecure directory left key file: %v", err)
	}
}

func closedLoopbackPort(t *testing.T) int {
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

func TestRunEndpointFlagsAndRuntimeFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	localKey := filepath.Join(dir, "local.key")
	localID, err := identity.Init(localKey)
	if err != nil {
		t.Fatal(err)
	}
	peerKey := filepath.Join(dir, "peer.key")
	peerID, err := identity.Init(peerKey)
	if err != nil {
		t.Fatal(err)
	}
	relayKey := filepath.Join(dir, "relay.key")
	relayID, err := identity.Init(relayKey)
	if err != nil {
		t.Fatal(err)
	}
	// Parse the peer key path only to keep a second distinct key file available.
	_ = peerKey
	if peerID == localID || relayID == localID || relayID == peerID {
		t.Fatal("generated peer IDs not distinct")
	}
	port := closedLoopbackPort(t)
	relay := fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", port, relayID.String())
	badCA := filepath.Join(dir, "bad-ca.pem")
	if err := os.WriteFile(badCA, []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}

	argErrorCases := [][]string{
		{"listen", "-key", localKey, "-relay", relay, "-peer", peerID.String(), "-timeout", "0s"},
		{"listen", "-key", localKey, "-relay", relay, "-peer", peerID.String(), "-timeout", "2s", "-bytes", "128"},
		{"dial", "-key", localKey, "-relay", relay, "-peer", peerID.String(), "-timeout", "2s", "-bytes", "1"},
		{"dial", "-key", localKey, "-relay", relay, "-peer", peerID.String(), "-timeout", "2s", "-unknown"},
		{"dial", "-key", localKey, "-relay", relay, "-peer", peerID.String(), "-timeout", "2s", "extra"},
		{"listen", "-key", localKey, "-relay", "/dns/relay.example.com/tcp/443/ws/p2p/" + relayID.String(), "-peer", peerID.String(), "-timeout", "2s"},
		{"listen", "-key", localKey, "-relay", relay, "-peer", "bad-peer", "-timeout", "2s"},
		{"listen", "-key", localKey, "-relay", relay, "-peer", localID.String(), "-timeout", "2s"},
		{"dial", "-key", localKey, "-relay", relay, "-peer", peerID.String(), "-timeout", "2s", "-ca", badCA},
		{"listen", "-key", filepath.Join(dir, "missing.key"), "-relay", relay, "-peer", peerID.String(), "-timeout", "2s"},
	}
	for _, args := range argErrorCases {
		stdout, stderr, code := runForTest(args...)
		if code != 2 && code != 1 {
			t.Fatalf("run(%v) = %d, want 1 or 2; stderr=%q", args, code, stderr)
		}
		if stdout != "" || stderr == "" {
			t.Fatalf("run(%v) stdout=%q stderr=%q", args, stdout, stderr)
		}
	}
	for _, role := range []string{"listen", "dial"} {
		args := []string{role, "-key", localKey, "-relay", relay, "-peer", peerID.String(), "-timeout", "1s"}
		stdout, stderr, code := runForTest(args...)
		if code != 1 {
			t.Fatalf("%s closed relay = %d, want 1; stderr=%q", role, code, stderr)
		}
		if stdout != "" || !strings.Contains(stderr, role+":") {
			t.Fatalf("%s closed relay stdout=%q stderr=%q", role, stdout, stderr)
		}
	}
}
