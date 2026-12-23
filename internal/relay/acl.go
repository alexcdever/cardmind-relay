package relay

import (
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

// ACL enforces the explicit peer allowlist.
type ACL struct {
	allowed map[peer.ID]struct{}
	grants  *Grants
}

func NewACL(peers []peer.ID) *ACL {
	return NewACLWithGrants(peers, nil)
}

// NewACLWithGrants additionally admits peers with unexpired token bindings.
func NewACLWithGrants(peers []peer.ID, grants *Grants) *ACL {
	allowed := make(map[peer.ID]struct{}, len(peers))
	for _, p := range peers {
		allowed[p] = struct{}{}
	}
	return &ACL{allowed: allowed, grants: grants}
}

func (a *ACL) AllowReserve(p peer.ID, _ ma.Multiaddr) bool {
	return a.isAllowed(p)
}

func (a *ACL) AllowConnect(src peer.ID, _ ma.Multiaddr, dest peer.ID) bool {
	return a.isAllowed(src) && a.isAllowed(dest)
}

func (a *ACL) isAllowed(p peer.ID) bool {
	_, ok := a.allowed[p]
	return ok || a.grants.Allowed(p)
}
