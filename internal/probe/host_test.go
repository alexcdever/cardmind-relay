package probe

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/libp2p/go-libp2p/core/peer"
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
	relayID := testPeerID(t)
	relay, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := peer.Decode(testPeerID(t))
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHost(loaded, relay, expected, nil)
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
