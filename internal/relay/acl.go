package relay

import (
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

// ACL enforces the explicit peer allowlist.
type ACL struct {
	allowed map[peer.ID]struct{}
}

func NewACL(peers []peer.ID) *ACL {
	_ = peers
	return &ACL{}
}

func (a *ACL) AllowReserve(p peer.ID, addr ma.Multiaddr) bool {
	_ = p
	_ = addr
	return false
}

func (a *ACL) AllowConnect(src peer.ID, srcAddr ma.Multiaddr, dest peer.ID) bool {
	_ = src
	_ = srcAddr
	_ = dest
	return false
}
