package relay

import (
	"crypto/rand"
	"strings"
	"testing"
	"time"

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

func TestACLStaticAndSessionGrants(t *testing.T) {
	staticPeer, boundPeer, unknownPeer := testPeer(t), testPeer(t), testPeer(t)
	now := time.Unix(1_800_000_000, 0)
	grants := NewGrantsWithClock(func() time.Time { return now })
	acl := NewACLWithGrants([]peer.ID{staticPeer}, grants)

	if !acl.AllowReserve(staticPeer, nil) {
		t.Fatal("static allowlisted reserve denied")
	}
	if acl.AllowReserve(unknownPeer, nil) {
		t.Fatal("peer without token was allowed to reserve")
	}
	if acl.AllowConnect(staticPeer, nil, unknownPeer) || acl.AllowConnect(unknownPeer, nil, staticPeer) {
		t.Fatal("unknown peer was allowed to connect")
	}

	expiry := now.Add(time.Hour)
	grants.Bind(boundPeer, expiry)
	if !acl.AllowReserve(boundPeer, nil) {
		t.Fatal("bound peer reserve denied")
	}
	if !acl.AllowConnect(boundPeer, nil, staticPeer) || !acl.AllowConnect(staticPeer, nil, boundPeer) {
		t.Fatal("bound peer should connect with a static peer")
	}
	if acl.AllowConnect(boundPeer, nil, unknownPeer) || acl.AllowConnect(unknownPeer, nil, boundPeer) {
		t.Fatal("bound peer connected to an unbound destination/source")
	}

	now = expiry
	if acl.AllowReserve(boundPeer, nil) {
		t.Fatal("expired binding was allowed to reserve")
	}
	if _, ok := grants.expiry(boundPeer); ok {
		t.Fatal("expired binding was not deleted lazily")
	}
	if !acl.AllowReserve(staticPeer, nil) {
		t.Fatal("static allowlist stopped working after grant expiry")
	}
}

func TestGrantsDoNotBindAlreadyExpiredPeer(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	grants := NewGrantsWithClock(func() time.Time { return now })
	p := testPeer(t)
	grants.Bind(p, now.Add(-time.Second))
	if grants.Allowed(p) {
		t.Fatal("already expired binding was stored")
	}
}

func TestReadAuthToken(t *testing.T) {
	valid := `{"token":"header.payload.signature"}` + "\n"
	token, err := readAuthToken(strings.NewReader(valid))
	if err != nil || token != "header.payload.signature" {
		t.Fatalf("readAuthToken = %q, %v", token, err)
	}
	if token, err := readAuthToken(strings.NewReader(`{"token":"a.b.c"}`)); err != nil || token != "a.b.c" {
		t.Fatalf("line without trailing newline = %q, %v", token, err)
	}
	bad := []string{
		"",
		"{}",
		`{"token":""}`,
		`{"token":1}`,
		`{"token":"a.b.c","extra":true}`,
		`{"token":"a.b.c","token":"d.e.f"}`,
		`{"token":"a.b.c"} trailing`,
		strings.Repeat("x", maxAuthMessageBytes+1),
	}
	for _, body := range bad {
		if _, err := readAuthToken(strings.NewReader(body)); err == nil {
			t.Fatalf("readAuthToken accepted %.80q", body)
		}
	}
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
