package relay

import (
	"testing"

	"github.com/libp2p/go-libp2p/core/network"
	ma "github.com/multiformats/go-multiaddr"
)

func TestOutboundBlockingGaterPolicy(t *testing.T) {
	g := newOutboundBlockingGater()
	id := testPeer(t)
	addr := ma.StringCast("/ip4/127.0.0.1/tcp/4001/ws")
	if g.InterceptPeerDial(id) {
		t.Fatal("InterceptPeerDial allowed outbound peer dial")
	}
	if g.InterceptAddrDial(id, addr) {
		t.Fatal("InterceptAddrDial allowed outbound address dial")
	}
	if !g.InterceptAccept(nil) {
		t.Fatal("InterceptAccept rejected inbound connection")
	}
	if !g.InterceptSecured(network.DirInbound, id, nil) {
		t.Fatal("InterceptSecured rejected inbound connection")
	}
	if g.InterceptSecured(network.DirOutbound, id, nil) {
		t.Fatal("InterceptSecured allowed outbound connection")
	}
	allow, reason := g.InterceptUpgraded(nil)
	if !allow || reason != 0 {
		t.Fatalf("InterceptUpgraded = (%v, %v), want (true, 0)", allow, reason)
	}
}
