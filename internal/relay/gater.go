package relay

import (
	"github.com/libp2p/go-libp2p/core/connmgr"
	"github.com/libp2p/go-libp2p/core/control"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

// outboundBlockingGater allows inbound relay connections and denies all
// outbound dials initiated by the relay host.
type outboundBlockingGater struct{}

var _ connmgr.ConnectionGater = (*outboundBlockingGater)(nil)

func newOutboundBlockingGater() *outboundBlockingGater {
	return &outboundBlockingGater{}
}

func (*outboundBlockingGater) InterceptPeerDial(peer.ID) bool {
	return false
}

func (*outboundBlockingGater) InterceptAddrDial(peer.ID, ma.Multiaddr) bool {
	return false
}

func (*outboundBlockingGater) InterceptAccept(network.ConnMultiaddrs) bool {
	return true
}

func (*outboundBlockingGater) InterceptSecured(dir network.Direction, _ peer.ID, _ network.ConnMultiaddrs) bool {
	return dir == network.DirInbound
}

func (*outboundBlockingGater) InterceptUpgraded(network.Conn) (bool, control.DisconnectReason) {
	return true, 0
}
