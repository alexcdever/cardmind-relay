package probe

import (
	"testing"

	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

type fakeConnAddrs struct {
	local  ma.Multiaddr
	remote ma.Multiaddr
}

func (f fakeConnAddrs) LocalMultiaddr() ma.Multiaddr  { return f.local }
func (f fakeConnAddrs) RemoteMultiaddr() ma.Multiaddr { return f.remote }

func mustPeer(t *testing.T, s string) peer.ID {
	t.Helper()
	id, err := peer.Decode(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustMA(t *testing.T, s string) ma.Multiaddr {
	t.Helper()
	addr, err := ma.NewMultiaddr(s)
	if err != nil {
		t.Fatal(err)
	}
	return addr
}

func TestProbeGaterAllowsOnlyRelayAndExpectedCircuit(t *testing.T) {
	relayID := testPeerID(t)
	relayPeer := mustPeer(t, relayID)
	expected := mustPeer(t, testPeerID(t))
	other := mustPeer(t, testPeerID(t))
	loopback, err := ParseRelayAddr("/ip4/127.0.0.1/tcp/4321/tls/sni/relay.example.com/ws/p2p/" + relayID)
	if err != nil {
		t.Fatal(err)
	}
	public, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		relay RelayAddr
		base  string
	}{
		"loopback": {relay: loopback, base: loopback.Base.String()},
		"public":   {relay: public, base: public.Base.String()},
	} {
		t.Run(name, func(t *testing.T) {
			g := NewProbeGater(tc.relay, expected)
			circuitBase := tc.base + "/p2p/" + relayID + "/p2p-circuit"
			circuitFull := circuitBase + "/p2p/" + expected.String()
			if !g.InterceptPeerDial(relayPeer) || !g.InterceptPeerDial(expected) || g.InterceptPeerDial(other) {
				t.Fatal("InterceptPeerDial decisions wrong")
			}
			allowedRelay := []string{tc.base}
			if name == "public" {
				allowedRelay = append(allowedRelay,
					"/ip4/203.0.113.9/tcp/443/tls/sni/relay.example.com/ws",
					"/ip6/2001:db8::9/tcp/443/tls/sni/RELAY.EXAMPLE.COM/ws",
				)
			}
			for _, raw := range allowedRelay {
				if !g.InterceptAddrDial(relayPeer, mustMA(t, raw)) {
					t.Fatalf("relay addr %s rejected", raw)
				}
			}
			rejectedRelay := []string{
				"/ip4/127.0.0.2/tcp/4321/tls/sni/relay.example.com/ws",
				"/ip4/127.0.0.1/tcp/4321/tls/sni/other.example.com/ws",
				"/ip4/127.0.0.1/tcp/4322/tls/sni/relay.example.com/ws",
				"/ip4/127.0.0.1/tcp/4321/tls/ws",
				"/ip4/127.0.0.1/tcp/4321/ws",
				circuitBase,
				circuitFull,
			}
			if name == "public" {
				rejectedRelay = append(rejectedRelay,
					"/ip4/203.0.113.9/tcp/8443/tls/sni/relay.example.com/ws",
					"/ip4/203.0.113.9/tcp/443/tls/sni/other.example.com/ws",
					"/ip4/203.0.113.9/tcp/443/tls/ws",
					"/ip4/203.0.113.9/tcp/443/tls/sni/relay.example.com/ws/p2p/"+relayID,
					"/dns/other.example.com/tcp/443/tls/ws",
				)
			}
			for _, raw := range rejectedRelay {
				addr, err := ma.NewMultiaddr(raw)
				if err != nil {
					t.Fatalf("test addr %q invalid: %v", raw, err)
				}
				if g.InterceptAddrDial(relayPeer, addr) {
					t.Fatalf("relay addr %s accepted", raw)
				}
			}
			if g.InterceptAddrDial(relayPeer, nil) {
				t.Fatal("nil relay addr accepted")
			}
			if !g.InterceptAddrDial(expected, mustMA(t, circuitBase)) || !g.InterceptAddrDial(expected, mustMA(t, circuitFull)) {
				t.Fatal("expected circuit address rejected")
			}
			rejectedCircuit := []string{
				tc.base,
				tc.base + "/p2p/" + relayID,
				circuitBase + "/p2p/" + other.String(),
				tc.base + "/p2p/" + other.String() + "/p2p-circuit",
				circuitBase + "/p2p-circuit",
				"/p2p/" + relayID + "/p2p-circuit",
			}
			if name == "public" {
				rejectedCircuit = append(rejectedCircuit,
					"/ip4/203.0.113.9/tcp/443/tls/sni/other.example.com/ws/p2p/"+relayID+"/p2p-circuit",
				)
			} else {
				rejectedCircuit = append(rejectedCircuit,
					"/ip4/127.0.0.2/tcp/4321/tls/sni/relay.example.com/ws/p2p/"+relayID+"/p2p-circuit",
				)
			}
			for _, raw := range rejectedCircuit {
				addr, err := ma.NewMultiaddr(raw)
				if err != nil {
					t.Fatalf("test circuit addr %q invalid: %v", raw, err)
				}
				if g.InterceptAddrDial(expected, addr) {
					t.Fatalf("bad circuit addr %s accepted", raw)
				}
			}
			if g.InterceptAddrDial(other, mustMA(t, circuitFull)) || g.InterceptAddrDial(other, mustMA(t, tc.base)) {
				t.Fatal("other peer dial accepted")
			}
			if !g.InterceptAccept(fakeConnAddrs{remote: mustMA(t, "/ip4/127.0.0.1/tcp/1/ws/p2p/"+relayID+"/p2p-circuit")}) {
				t.Fatal("relayed inbound accept rejected")
			}
			if g.InterceptAccept(fakeConnAddrs{remote: mustMA(t, "/ip4/127.0.0.1/tcp/1/ws")}) {
				t.Fatal("direct inbound accept allowed")
			}
			if g.InterceptAccept(fakeConnAddrs{}) || g.InterceptAccept(nil) {
				t.Fatal("nil inbound accept allowed")
			}
			if !g.InterceptSecured(network.DirInbound, expected, nil) || g.InterceptSecured(network.DirInbound, relayPeer, nil) || g.InterceptSecured(network.DirInbound, other, nil) {
				t.Fatal("inbound secured decisions wrong")
			}
			if !g.InterceptSecured(network.DirOutbound, relayPeer, nil) || !g.InterceptSecured(network.DirOutbound, expected, nil) || g.InterceptSecured(network.DirOutbound, other, nil) {
				t.Fatal("outbound secured decisions wrong")
			}
			ok, reason := g.InterceptUpgraded(nil)
			if !ok || reason != 0 {
				t.Fatal("InterceptUpgraded rejected")
			}
		})
	}
}

func TestResolvedPublicRelayBaseEdgeValidation(t *testing.T) {
	relayID := testPeerID(t)
	relay, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID)
	if err != nil {
		t.Fatal(err)
	}
	g := NewProbeGater(relay, mustPeer(t, testPeerID(t)))
	valid := []string{
		"/ip4/203.0.113.9/tcp/443/tls/sni/relay.example.com/ws",
		"/ip6/2001:db8::1/tcp/443/tls/sni/relay.example.com/ws",
	}
	for _, raw := range valid {
		if !g.allowedRelayBase(mustMA(t, raw)) {
			t.Fatalf("valid resolved base %s rejected", raw)
		}
	}
	invalid := []string{
		"/dns/relay.example.com/tcp/443/tls/sni/relay.example.com/ws",
		"/ip4/203.0.113.9/tcp/443/tls/ws",
		"/ip4/203.0.113.9/tcp/443/tls/sni/relay.example.com/ws/p2p/" + relayID,
		"/ip4/203.0.113.9/tcp/443/ws/sni/relay.example.com",
		"/ip4/203.0.113.9/tcp/443/tls/sni/other.example.com/ws",
		"/ip4/203.0.113.9/tcp/8443/tls/sni/relay.example.com/ws",
		"/ip4/203.0.113.9/tcp/443/tls/ws/ws",
		"/ip4/203.0.113.9/ws/tls/sni/relay.example.com/tcp/443",
	}
	for _, raw := range invalid {
		if g.allowedRelayBase(mustMA(t, raw)) {
			t.Fatalf("invalid resolved base %s accepted", raw)
		}
	}
	if hasProtocol(mustMA(t, "/ip4/127.0.0.1/tcp/1/ws"), ma.P_CIRCUIT) {
		t.Fatal("hasProtocol found circuit in direct addr")
	}
}
