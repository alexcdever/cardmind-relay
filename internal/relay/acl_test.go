package relay

import (
	"crypto/rand"
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

func testPeer(t *testing.T) peer.ID {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestACLAllowlistBoundaries(t *testing.T) {
	allowedA, allowedB := testPeer(t), testPeer(t)
	denied := testPeer(t)
	acl := NewACL([]peer.ID{allowedA, allowedB})
	loopback := ma.StringCast("/ip4/127.0.0.1/tcp/4001/ws")
	otherIP := ma.StringCast("/ip4/203.0.113.9/tcp/4001/ws")
	if !acl.AllowReserve(allowedA, loopback) || !acl.AllowReserve(allowedA, otherIP) {
		t.Fatal("allowlisted peer reserve was not IP-independent")
	}
	if acl.AllowReserve(denied, loopback) {
		t.Fatal("non-allowlisted peer reserve allowed")
	}
	if !acl.AllowConnect(allowedA, loopback, allowedB) {
		t.Fatal("allowlisted connect denied")
	}
	if acl.AllowConnect(denied, loopback, allowedA) {
		t.Fatal("non-allowlisted source allowed")
	}
	if acl.AllowConnect(allowedA, loopback, denied) {
		t.Fatal("non-allowlisted destination allowed")
	}
	if acl.AllowConnect(denied, otherIP, denied) {
		t.Fatal("non-allowlisted pair allowed")
	}
}
