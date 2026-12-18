package probe_test

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"
	"github.com/libp2p/go-libp2p/core/protocol"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/proto"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/util"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
	ma "github.com/multiformats/go-multiaddr"
)

const (
	testProbeProtocol   = "/cardmind/p04/probe/1.0.0"
	testSyntheticMarker = "CARDMIND-P04-PROBE-SYNTHETIC"
	testPayloadDelta    = 137
	testFrameBData      = byte(1)
	testFrameAData      = byte(2)
	testFrameEchoB      = byte(3)
	testFrameEchoA      = byte(4)
	testFrameVerified   = byte(5)
	testFrameConfirmed  = byte(6)
	testFrameDone       = byte(7)
)

func newRoguePeerHost(t *testing.T, keyPath string) host.Host {
	t.Helper()
	id, err := identity.Load(keyPath)
	if err != nil {
		t.Fatalf("load rogue identity: %v", err)
	}
	h, err := libp2p.New(
		libp2p.Identity(id.Key),
		libp2p.NoListenAddrs,
		libp2p.Transport(ws.New),
		libp2p.Security(noise.ID, noise.New),
		libp2p.EnableRelay(),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
	if err != nil {
		t.Fatalf("new rogue host: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func serviceWSAddr(wsPort int, relayID peer.ID) (ma.Multiaddr, peer.AddrInfo) {
	base := ma.StringCast(fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", wsPort))
	return base, peer.AddrInfo{ID: relayID, Addrs: []ma.Multiaddr{base}}
}

func reserveRogueRelay(t *testing.T, h host.Host, wsPort int, relayID peer.ID) {
	t.Helper()
	base, info := serviceWSAddr(wsPort, relayID)
	h.Peerstore().AddAddrs(relayID, []ma.Multiaddr{base}, peerstore.TempAddrTTL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Connect(ctx, info); err != nil {
		t.Fatalf("rogue connect relay: %v", err)
	}
	stream, err := h.NewStream(ctx, relayID, proto.ProtoIDv2Hop)
	if err != nil {
		t.Fatalf("rogue open hop stream: %v", err)
	}
	defer stream.Close()
	rd := util.NewDelimitedReader(stream, 1<<16)
	defer rd.Close()
	wr := util.NewDelimitedWriter(stream)
	msg := pbv2.HopMessage{Type: pbv2.HopMessage_RESERVE.Enum()}
	if err := wr.WriteMsg(&msg); err != nil {
		t.Fatalf("rogue reserve write: %v", err)
	}
	var resp pbv2.HopMessage
	if err := rd.ReadMsg(&resp); err != nil {
		t.Fatalf("rogue reserve read: %v", err)
	}
	if resp.GetStatus() != pbv2.Status_OK {
		t.Fatalf("rogue reserve status = %v", resp.GetStatus())
	}
}

func rogueCircuitStream(t *testing.T, h host.Host, wsPort int, relayID, target peer.ID) network.Stream {
	t.Helper()
	base, _ := serviceWSAddr(wsPort, relayID)
	circuitRaw := base.String() + "/p2p/" + relayID.String() + "/p2p-circuit/p2p/" + target.String()
	circuit := ma.StringCast(circuitRaw)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := h.Connect(ctx, peer.AddrInfo{ID: target, Addrs: []ma.Multiaddr{circuit}}); err != nil {
		t.Fatalf("rogue circuit connect: %v", err)
	}
	streamCtx := network.WithAllowLimitedConn(ctx, "rogue exchange")
	streamCtx = network.WithNoDial(streamCtx, "rogue already connected")
	stream, err := h.NewStream(streamCtx, target, protocol.ID(testProbeProtocol))
	if err != nil {
		t.Fatalf("rogue open exchange stream: %v", err)
	}
	return stream
}

func writeTestFrame(w io.Writer, typ byte, payload []byte) error {
	var head [5]byte
	head[0] = typ
	binary.BigEndian.PutUint32(head[1:], uint32(len(payload)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		_, err := w.Write(payload)
		return err
	}
	return nil
}

func readTestFrame(r io.Reader) (byte, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > 1<<20 {
		return 0, nil, fmt.Errorf("test frame too large: %d", n)
	}
	payload := make([]byte, n)
	if n > 0 {
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, nil, err
		}
	}
	return head[0], payload, nil
}

func testPayload(role string, size int) []byte {
	prefix := testSyntheticMarker + role + ":"
	out := make([]byte, size)
	copy(out, prefix)
	if size > len(prefix) {
		_, _ = rand.Read(out[len(prefix):])
	}
	return out
}

func testVerified(nB, nA int) []byte {
	out := make([]byte, 16)
	copy(out, "VERIFIED")
	binary.BigEndian.PutUint32(out[8:12], uint32(nB))
	binary.BigEndian.PutUint32(out[12:16], uint32(nA))
	return out
}

func rogueListenerScript(mode string, done <-chan struct{}) func(network.Stream) {
	return func(s network.Stream) {
		defer s.Close()
		typ, bData, err := readTestFrame(s)
		if err != nil || typ != testFrameBData {
			return
		}
		aData := testPayload("listen", len(bData)+testPayloadDelta)
		switch mode {
		case "divergent_echo":
			_ = writeTestFrame(s, testFrameAData, aData)
			bad := append([]byte(nil), bData...)
			bad[len(bad)-1] ^= 1
			_ = writeTestFrame(s, testFrameEchoB, bad)
		case "truncated_echo":
			_ = writeTestFrame(s, testFrameAData, aData)
		case "wrong_length":
			_ = writeTestFrame(s, testFrameAData, testPayload("listen", len(bData)))
		case "no_confirmation":
			_ = writeTestFrame(s, testFrameAData, aData)
			_ = writeTestFrame(s, testFrameEchoB, bData)
			_, _, _ = readTestFrame(s)
			_, _, _ = readTestFrame(s)
		case "confirmation_timeout":
			_ = writeTestFrame(s, testFrameAData, aData)
			_ = writeTestFrame(s, testFrameEchoB, bData)
			_, _, _ = readTestFrame(s)
			_, _, _ = readTestFrame(s)
			select {
			case <-done:
			case <-time.After(4 * time.Second):
			}
		}
	}
}

func rogueDialerScript(mode string, done <-chan struct{}) func(network.Stream) {
	return func(s network.Stream) {
		defer s.Close()
		bData := testPayload("dial", 256)
		if err := writeTestFrame(s, testFrameBData, bData); err != nil {
			return
		}
		typ, aData, err := readTestFrame(s)
		if err != nil || typ != testFrameAData {
			return
		}
		if _, _, err := readTestFrame(s); err != nil {
			return
		}
		switch mode {
		case "divergent_echo":
			bad := append([]byte(nil), aData...)
			bad[len(bad)-1] ^= 1
			_ = writeTestFrame(s, testFrameEchoA, bad)
		case "truncated_verified":
			_ = writeTestFrame(s, testFrameEchoA, aData)
			var head [5]byte
			head[0] = testFrameVerified
			binary.BigEndian.PutUint32(head[1:], 16)
			_, _ = s.Write(head[:])
			_, _ = s.Write([]byte("VERI"))
		case "missing_done":
			_ = writeTestFrame(s, testFrameEchoA, aData)
			_ = writeTestFrame(s, testFrameVerified, testVerified(len(bData), len(aData)))
			_, _, _ = readTestFrame(s)
		case "done_timeout":
			_ = writeTestFrame(s, testFrameEchoA, aData)
			_ = writeTestFrame(s, testFrameVerified, testVerified(len(bData), len(aData)))
			_, _, _ = readTestFrame(s)
			select {
			case <-done:
			case <-time.After(4 * time.Second):
			}
		}
	}
}

type rogueHostGuard struct {
	host host.Host
	mu   sync.Mutex
	done chan struct{}
}

func (g *rogueHostGuard) close() {
	g.mu.Lock()
	select {
	case <-g.done:
	default:
		close(g.done)
	}
	g.mu.Unlock()
	_ = g.host.Close()
}

func waitRelayIdle(t *testing.T, mgmtPort int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		m := serviceMetrics(t, mgmtPort)
		if m["cardmind_relay_reservations_active"] == 0 && m["cardmind_relay_forwarded_circuits_active"] == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay did not return idle: %v", m)
		}
		time.Sleep(25 * time.Millisecond)
	}
}
