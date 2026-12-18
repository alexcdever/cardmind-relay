package probe

import (
	"net"
	"strings"

	"github.com/libp2p/go-libp2p/core/connmgr"
	"github.com/libp2p/go-libp2p/core/control"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

// ProbeGater permits only dials to the explicit relay and circuits to the
// expected peer, plus inbound connections on the relayed path from that peer.
type ProbeGater struct {
	relay    RelayAddr
	expected peer.ID
}

var _ connmgr.ConnectionGater = (*ProbeGater)(nil)

func NewProbeGater(relay RelayAddr, expected peer.ID) *ProbeGater {
	return &ProbeGater{relay: relay, expected: expected}
}

func (g *ProbeGater) InterceptPeerDial(p peer.ID) bool {
	return p == g.relay.RelayID || p == g.expected
}

func (g *ProbeGater) InterceptAddrDial(p peer.ID, addr ma.Multiaddr) bool {
	if addr == nil {
		return false
	}
	if p == g.relay.RelayID {
		return g.allowedRelayBase(addr)
	}
	if p == g.expected {
		return g.allowedCircuitAddr(addr)
	}
	return false
}

func (g *ProbeGater) InterceptAccept(addrs network.ConnMultiaddrs) bool {
	if addrs == nil {
		return false
	}
	remote := addrs.RemoteMultiaddr()
	return remote != nil && hasProtocol(remote, ma.P_CIRCUIT)
}

func (g *ProbeGater) InterceptSecured(dir network.Direction, p peer.ID, _ network.ConnMultiaddrs) bool {
	if dir == network.DirInbound {
		return p == g.expected
	}
	return p == g.relay.RelayID || p == g.expected
}

func (g *ProbeGater) InterceptUpgraded(network.Conn) (bool, control.DisconnectReason) {
	return true, 0
}

func (g *ProbeGater) allowedRelayBase(addr ma.Multiaddr) bool {
	if addr.Equal(g.relay.Base) {
		return true
	}
	if g.relay.Loopback {
		return false
	}
	return isResolvedPublicRelayBase(addr, g.relay)
}

func isResolvedPublicRelayBase(addr ma.Multiaddr, relay RelayAddr) bool {
	protos := addr.Protocols()
	if len(protos) != 5 || (protos[0].Code != ma.P_IP4 && protos[0].Code != ma.P_IP6) || protos[1].Code != ma.P_TCP || protos[2].Code != ma.P_TLS || protos[3].Code != ma.P_SNI || protos[4].Code != ma.P_WS {
		return false
	}
	host, err := addr.ValueForProtocol(protos[0].Code)
	if err != nil || net.ParseIP(host) == nil {
		return false
	}
	port, err := addr.ValueForProtocol(ma.P_TCP)
	if err != nil || port != "443" {
		return false
	}
	sni, err := addr.ValueForProtocol(ma.P_SNI)
	if err != nil || !strings.EqualFold(sni, relay.Domain) {
		return false
	}
	return true
}

func (g *ProbeGater) allowedCircuitAddr(addr ma.Multiaddr) bool {
	s := addr.String()
	const circuit = "/p2p-circuit"
	if strings.Count(s, circuit) != 1 {
		return false
	}
	before, after, _ := strings.Cut(s, circuit)
	if after != "" && after != "/p2p/"+g.expected.String() {
		return false
	}
	relaySuffix := "/p2p/" + g.relay.RelayID.String()
	if !strings.HasSuffix(before, relaySuffix) {
		return false
	}
	baseRaw := strings.TrimSuffix(before, relaySuffix)
	base, err := ma.NewMultiaddr(baseRaw)
	if err != nil {
		return false
	}
	return g.allowedRelayBase(base)
}

func hasProtocol(addr ma.Multiaddr, code int) bool {
	for _, p := range addr.Protocols() {
		if p.Code == code {
			return true
		}
	}
	return false
}
