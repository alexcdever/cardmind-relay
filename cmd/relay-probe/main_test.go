package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

func runForTest(args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return stdout.String(), stderr.String(), code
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
