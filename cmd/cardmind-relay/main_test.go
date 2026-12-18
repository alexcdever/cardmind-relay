package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunUsageErrors(t *testing.T) {
	cases := [][]string{
		nil,
		{"unknown"},
		{"init"},
		{"init", "-key"},
		{"serve"},
		{"serve", "-config"},
	}
	for _, args := range cases {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code == 0 {
			t.Fatalf("run(%v) = 0, want nonzero", args)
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
