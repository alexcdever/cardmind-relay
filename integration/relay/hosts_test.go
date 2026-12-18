package relay_test

import (
	"context"
	"crypto/rand"
	"fmt"
	"testing"
	"time"

	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
	ma "github.com/multiformats/go-multiaddr"
)

func newWSTestHost(t *testing.T) host.Host {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h, err := libp2p.New(
		libp2p.Identity(priv),
		libp2p.NoListenAddrs,
		libp2p.EnableRelay(),
		libp2p.Transport(ws.New),
		libp2p.Security(noise.ID, noise.New),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
	if err != nil {
		t.Fatalf("new ws host: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func relayWSMultiaddr(t *testing.T, port int) ma.Multiaddr {
	t.Helper()
	addr, err := ma.NewMultiaddr(fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", port))
	if err != nil {
		t.Fatal(err)
	}
	return addr
}

func relayAddrInfo(t *testing.T, port int, relayID peer.ID) peer.AddrInfo {
	t.Helper()
	return peer.AddrInfo{ID: relayID, Addrs: []ma.Multiaddr{relayWSMultiaddr(t, port)}}
}

func circuitAddr(t *testing.T, wsPort int, relayID, targetID peer.ID) ma.Multiaddr {
	t.Helper()
	addr, err := ma.NewMultiaddr(fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws/p2p/%s/p2p-circuit/p2p/%s", wsPort, relayID, targetID))
	if err != nil {
		t.Fatal(err)
	}
	return addr
}

func ctxWithTimeout(t *testing.T, d time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), d)
}

func peerDecode(text string) (peer.ID, error) {
	return peer.Decode(text)
}

func peerAddrInfo(id peer.ID, addr ma.Multiaddr) peer.AddrInfo {
	return peer.AddrInfo{ID: id, Addrs: []ma.Multiaddr{addr}}
}
