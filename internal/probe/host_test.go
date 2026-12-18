package probe

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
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
	if direct := directListenAddrs(h); len(direct) != 0 {
		t.Fatalf("directListenAddrs(NewHost) = %v", direct)
	}
	for _, pid := range h.Mux().Protocols() {
		if pid == "/ipfs/ping/1.0.0" {
			t.Fatal("host enabled ping service")
		}
	}
}

func TestNewHostRejectsMissingIdentity(t *testing.T) {
	relayID := testPeerID(t)
	relay, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID)
	if err != nil {
		t.Fatal(err)
	}
	expected, err := peer.Decode(testPeerID(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewHost(identity.Identity{}, relay, expected, nil); err == nil {
		t.Fatal("NewHost accepted missing identity")
	}
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewHost(identity.Identity{Key: priv}, relay, expected, nil); err == nil {
		t.Fatal("NewHost accepted missing peer ID")
	}
}

type fakeListenNet struct {
	network.Network
	addrs []ma.Multiaddr
}

func (n fakeListenNet) ListenAddresses() []ma.Multiaddr { return n.addrs }

type fakeListenHost struct {
	host.Host
	net network.Network
}

func (h fakeListenHost) Network() network.Network { return h.net }

func TestDirectListenAddrsFiltersCircuit(t *testing.T) {
	direct := "/ip4/127.0.0.1/tcp/4321/ws"
	h := fakeListenHost{net: fakeListenNet{addrs: []ma.Multiaddr{ma.StringCast("/p2p-circuit"), ma.StringCast(direct)}}}
	got := directListenAddrs(h)
	if len(got) != 1 || got[0] != direct {
		t.Fatalf("directListenAddrs = %v, want [%s]", got, direct)
	}
	h.net = fakeListenNet{addrs: []ma.Multiaddr{ma.StringCast("/p2p-circuit")}}
	if got := directListenAddrs(h); len(got) != 0 {
		t.Fatalf("directListenAddrs circuit only = %v", got)
	}
}
