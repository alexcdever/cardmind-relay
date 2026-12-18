package probe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexcdever/cardmind-relay/internal/identity"
)

func TestNewHostHasNoListenAddresses(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "host.key")
	id, err := identity.Init(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := identity.Load(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHost(loaded, nil)
	if err != nil {
		t.Fatalf("NewHost: %v", err)
	}
	defer func() { _ = h.Close() }()
	if h.ID() != id {
		t.Fatalf("host ID = %s, want %s", h.ID(), id)
	}
	for _, addr := range h.Network().ListenAddresses() {
		if addr.String() != "/p2p-circuit" {
			t.Fatalf("host has non-circuit listen address: %s", addr)
		}
		if strings.Contains(addr.String(), "/ip4/") || strings.Contains(addr.String(), "/ip6/") || strings.Contains(addr.String(), "/tcp/") || strings.Contains(addr.String(), "/ws") {
			t.Fatalf("host has direct listen address: %s", addr)
		}
	}
	for _, addr := range h.Addrs() {
		if strings.Contains(addr.String(), "/ip4/") || strings.Contains(addr.String(), "/ip6/") || strings.Contains(addr.String(), "/tcp/") || strings.Contains(addr.String(), "/ws") {
			t.Fatalf("host advertises direct address: %s", addr)
		}
	}
}
