package relay_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/proto"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/util"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
)

const exchangeProtocol = "/cardmind/p05/exchange/1.0.0"

func writeFrame(w io.Writer, payload []byte) error {
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], uint32(len(payload)))
	if _, err := w.Write(head[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func readFrame(r io.Reader) ([]byte, error) {
	var head [4]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > 1<<20 {
		return nil, fmt.Errorf("frame too large: %d", n)
	}
	out := make([]byte, n)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, err
	}
	return out, nil
}

func rawReserve(t *testing.T, h host.Host, relayInfo peer.AddrInfo) (*pbv2.Reservation, []byte) {
	t.Helper()
	ctx, cancel := ctxWithTimeout(t, 5*time.Second)
	defer cancel()
	h.Peerstore().AddAddrs(relayInfo.ID, relayInfo.Addrs, peerstore.TempAddrTTL)
	if err := h.Connect(ctx, relayInfo); err != nil {
		t.Fatalf("connect relay: %v", err)
	}
	stream, err := h.NewStream(ctx, relayInfo.ID, proto.ProtoIDv2Hop)
	if err != nil {
		t.Fatalf("open hop stream: %v", err)
	}
	defer stream.Close()
	rd := util.NewDelimitedReader(stream, 4096)
	defer rd.Close()
	wr := util.NewDelimitedWriter(stream)
	msg := pbv2.HopMessage{Type: pbv2.HopMessage_RESERVE.Enum()}
	if err := wr.WriteMsg(&msg); err != nil {
		t.Fatalf("write reserve: %v", err)
	}
	var resp pbv2.HopMessage
	if err := rd.ReadMsg(&resp); err != nil {
		t.Fatalf("read reserve response: %v", err)
	}
	if resp.GetStatus() != pbv2.Status_OK {
		t.Fatalf("reserve status = %v", resp.GetStatus())
	}
	rsvp := resp.GetReservation()
	if rsvp == nil || len(rsvp.GetVoucher()) == 0 {
		t.Fatal("reserve response missing reservation voucher")
	}
	return rsvp, append([]byte(nil), rsvp.GetVoucher()...)
}

func assertNoFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("dir %s not empty: %v", dir, entries)
	}
}

func scanTreeForNeedles(t *testing.T, dir string, needles [][]byte) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		for _, needle := range needles {
			if len(needle) > 0 && bytes.Contains(data, needle) {
				t.Fatalf("file %s contains sensitive marker %x", path, needle[:min(8, len(needle))])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func metadataNeedles(payloadA, payloadB, voucher, keyData []byte) [][]byte {
	needles := [][]byte{
		payloadA, payloadB,
		[]byte(base64.StdEncoding.EncodeToString(payloadA)),
		[]byte(base64.StdEncoding.EncodeToString(payloadB)),
		voucher,
		[]byte(base64.StdEncoding.EncodeToString(voucher)),
		[]byte(hex.EncodeToString(voucher)),
	}
	if len(keyData) > 0 {
		needles = append(needles,
			keyData,
			[]byte(hex.EncodeToString(keyData)),
			[]byte(base64.StdEncoding.EncodeToString(keyData)),
		)
	}
	return needles
}

func TestRelayOnlyEncryptedBidirectionalTransferAndMetrics(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	initOut, initErr, code := runCLI(t, bin, "init", "-key", keyPath)
	if code != 0 {
		t.Fatalf("init failed: %d %s", code, initErr)
	}
	relayID, err := peerDecode(strings.TrimSpace(initOut))
	if err != nil {
		t.Fatal(err)
	}
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	hostA := newWSTestHost(t)
	hostB := newWSTestHost(t)
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfig(t, dir, wsPort, mgmtPort, keyPath, []string{hostA.ID().String(), hostB.ID().String()})
	proc := startServe(t, bin, cfgPath)
	waitHealthz(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort), 10*time.Second)

	metricsURL := fmt.Sprintf("http://127.0.0.1:%d/metrics", mgmtPort)
	status, body := httpGetStatus(t, metricsURL)
	if status != http.StatusOK {
		t.Fatalf("initial metrics status = %d", status)
	}
	before := parseMetricsText(t, body)

	markerA := "P04-C5-SYNTHETIC-A-9f3a"
	markerB := "P04-C5-SYNTHETIC-B-7c1e"
	payloadA := append([]byte(markerA), make([]byte, 96)...)
	payloadB := append([]byte(markerB), make([]byte, 112)...)
	if _, err := rand.Read(payloadA[len(markerA):]); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(payloadB[len(markerB):]); err != nil {
		t.Fatal(err)
	}

	aReceived := make(chan []byte, 1)
	aErr := make(chan error, 1)
	hostA.SetStreamHandler(exchangeProtocol, func(s network.Stream) {
		defer s.Close()
		got, err := readFrame(s)
		if err != nil {
			aErr <- err
			return
		}
		if err := writeFrame(s, payloadA); err != nil {
			aErr <- err
			return
		}
		aReceived <- got
		aErr <- nil
	})

	rsvpMsg, voucher := rawReserve(t, hostA, relayAddrInfo(t, wsPort, relayID))
	if rsvpMsg == nil {
		t.Fatal("nil reservation")
	}

	circuit := circuitAddr(t, wsPort, relayID, hostA.ID())
	ctx, cancel := ctxWithTimeout(t, 8*time.Second)
	defer cancel()
	if err := hostB.Connect(ctx, peerAddrInfo(hostA.ID(), circuit)); err != nil {
		t.Fatalf("relay connect: %v", err)
	}
	connsB := hostB.Network().ConnsToPeer(hostA.ID())
	connsA := hostA.Network().ConnsToPeer(hostB.ID())
	if len(connsB) != 1 || len(connsA) != 1 {
		t.Fatalf("conn counts A=%d B=%d, want 1 each", len(connsA), len(connsB))
	}
	connB, connA := connsB[0], connsA[0]
	if !connB.Stat().Limited || !connA.Stat().Limited {
		t.Fatalf("limited flag A=%v B=%v, want both true", connA.Stat().Limited, connB.Stat().Limited)
	}
	if connB.RemotePeer() != hostA.ID() || connA.RemotePeer() != hostB.ID() {
		t.Fatalf("remote peers A=%s B=%s", connA.RemotePeer(), connB.RemotePeer())
	}
	if !strings.Contains(connA.RemoteMultiaddr().String(), "/p2p-circuit") || !strings.Contains(connB.RemoteMultiaddr().String(), "/p2p-circuit") {
		t.Fatalf("remote addrs A=%s B=%s, want circuit", connA.RemoteMultiaddr(), connB.RemoteMultiaddr())
	}
	if connB.ConnState().Transport != "p2p-circuit" {
		t.Fatalf("outbound transport = %q, want p2p-circuit", connB.ConnState().Transport)
	}
	if connA.ConnState().Security != noise.ID {
		t.Fatalf("inbound security = %q, want %q", connA.ConnState().Security, noise.ID)
	}
	for name, h := range map[string]host.Host{"A": hostA, "B": hostB} {
		for _, addr := range h.Network().ListenAddresses() {
			s := addr.String()
			if strings.Contains(s, "/ip4/") || strings.Contains(s, "/ip6/") || strings.Contains(s, "/tcp/") || strings.Contains(s, "/ws") {
				t.Fatalf("host %s has direct listen address %s", name, s)
			}
		}
	}

	limitedCtx := network.WithAllowLimitedConn(ctx, "p05-exchange")
	stream, err := hostB.NewStream(limitedCtx, hostA.ID(), exchangeProtocol)
	if err != nil {
		t.Fatalf("open relayed stream: %v", err)
	}
	if err := writeFrame(stream, payloadB); err != nil {
		t.Fatalf("write payloadB: %v", err)
	}
	gotA, err := readFrame(stream)
	if err != nil {
		t.Fatalf("read payloadA: %v", err)
	}
	_ = stream.Close()
	if !bytes.Equal(gotA, payloadA) {
		t.Fatal("B received payload differs byte-for-byte from A payload")
	}
	select {
	case aGot := <-aReceived:
		if !bytes.Equal(aGot, payloadB) {
			t.Fatal("A received payload differs byte-for-byte from B payload")
		}
		if err := <-aErr; err != nil {
			t.Fatalf("A handler error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("A did not receive relayed payload")
	}

	status, body = httpGetStatus(t, metricsURL)
	if status != http.StatusOK {
		t.Fatalf("after metrics status = %d", status)
	}
	after := parseMetricsText(t, body)
	allowedChanges := map[string]bool{
		"cardmind_relay_reservations_total":                          true,
		"cardmind_relay_reservations_active":                         true,
		"cardmind_relay_forwarded_connections_total":                 true,
		"cardmind_relay_forwarded_circuits_active":                   true,
		"cardmind_relay_forwarded_bytes_total":                       true,
		"cardmind_relay_forwarded_bytes_source_to_destination_total": true,
		"cardmind_relay_forwarded_bytes_destination_to_source_total": true,
	}
	for key, beforeVal := range before {
		afterVal := after[key]
		if afterVal != beforeVal && !allowedChanges[key] {
			t.Fatalf("unexpected metric change %s: %d -> %d", key, beforeVal, afterVal)
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			t.Fatalf("unexpected new metric %s", key)
		}
	}
	if after["cardmind_relay_reservations_total"] != before["cardmind_relay_reservations_total"]+1 {
		t.Fatalf("reservations_total = %d, want +1", after["cardmind_relay_reservations_total"])
	}
	if after["cardmind_relay_reservations_active"] != before["cardmind_relay_reservations_active"]+1 {
		t.Fatalf("reservations_active = %d, want +1", after["cardmind_relay_reservations_active"])
	}
	if after["cardmind_relay_forwarded_connections_total"] != before["cardmind_relay_forwarded_connections_total"]+1 {
		t.Fatalf("forwarded_connections_total = %d, want +1", after["cardmind_relay_forwarded_connections_total"])
	}
	if after["cardmind_relay_forwarded_circuits_active"] != 1 {
		t.Fatalf("forwarded_circuits_active = %d, want 1", after["cardmind_relay_forwarded_circuits_active"])
	}
	wantMinBytes := before["cardmind_relay_forwarded_bytes_total"] + int64(len(payloadA)+len(payloadB))
	if after["cardmind_relay_forwarded_bytes_total"] < wantMinBytes {
		t.Fatalf("forwarded_bytes_total = %d, want at least %d", after["cardmind_relay_forwarded_bytes_total"], wantMinBytes)
	}
	if after["cardmind_relay_active"] != 1 || after["cardmind_relay_reservations_rejected_total"] != 0 || after["cardmind_relay_forwarded_connections_rejected_total"] != 0 {
		t.Fatalf("unexpected non-traffic metrics: %v", after)
	}

	_ = hostB.Network().ClosePeer(hostA.ID())
	_ = hostA.Network().ClosePeer(hostB.ID())
	_ = hostA.Network().ClosePeer(relayID)
	_ = hostB.Network().ClosePeer(relayID)
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, body = httpGetStatus(t, metricsURL)
		settled := parseMetricsText(t, body)
		if settled["cardmind_relay_reservations_active"] == 0 && settled["cardmind_relay_forwarded_circuits_active"] == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay metrics did not settle after disconnect: %v", settled)
		}
		time.Sleep(25 * time.Millisecond)
	}
	procCode := proc.stop(t)
	if procCode != 0 {
		t.Fatalf("serve exit = %d, stderr=%q", procCode, proc.stderr.String())
	}

	logNeedles := metadataNeedles(payloadA, payloadB, voucher, keyData)
	logs := proc.stdout.String() + proc.stderr.String()
	for _, needle := range logNeedles {
		if len(needle) > 0 && strings.Contains(logs, string(needle)) {
			t.Fatal("service log leaked payload, voucher or key material")
		}
	}
	assertNoFiles(t, proc.workDir)
	assertNoFiles(t, proc.tmpDir)
	diskNeedles := append(metadataNeedles(payloadA, payloadB, voucher, nil),
		[]byte(hex.EncodeToString(keyData)),
		[]byte(base64.StdEncoding.EncodeToString(keyData)),
	)
	scanTreeForNeedles(t, dir, diskNeedles)
}
