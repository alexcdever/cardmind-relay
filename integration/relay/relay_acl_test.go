package relay_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	circuitv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/proto"
	"github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/util"
)

func TestReservationAnnouncementVoucherAndACL(t *testing.T) {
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
	hostA := newWSTestHost(t)
	hostB := newWSTestHost(t)
	hostE := newWSTestHost(t)
	hostC := newWSTestHost(t)
	hostD := newWSTestHost(t)
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfig(t, dir, wsPort, mgmtPort, keyPath, []string{hostA.ID().String(), hostB.ID().String(), hostE.ID().String()})
	proc := startServe(t, bin, cfgPath)
	defer proc.stop(t)
	waitHealthz(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort), 10*time.Second)

	relayInfo := relayAddrInfo(t, wsPort, relayID)
	ctxA, cancelA := ctxWithTimeout(t, 5*time.Second)
	defer cancelA()
	rsvp, err := circuitv2.Reserve(ctxA, hostA, relayInfo)
	if err != nil {
		t.Fatalf("allowed reserve: %v", err)
	}
	wantAddr := fmt.Sprintf("/dns/relay.p04.example/tcp/443/tls/ws/p2p/%s", relayID)
	if len(rsvp.Addrs) != 1 || rsvp.Addrs[0].String() != wantAddr {
		t.Fatalf("reservation addrs = %v, want only %s", rsvp.Addrs, wantAddr)
	}
	for _, a := range rsvp.Addrs {
		s := a.String()
		if strings.Contains(s, "127.0.0.1") || strings.Contains(s, "::1") || strings.Contains(s, "/ip4/") || strings.Contains(s, "/ip6/") {
			t.Fatalf("reservation leaked loopback/IP address: %s", s)
		}
	}
	if rsvp.Voucher == nil {
		t.Fatal("reservation voucher missing")
	}
	if rsvp.Voucher.Relay != relayID {
		t.Fatalf("voucher relay = %s, want %s", rsvp.Voucher.Relay, relayID)
	}
	if rsvp.Voucher.Peer != hostA.ID() {
		t.Fatalf("voucher peer = %s, want %s", rsvp.Voucher.Peer, hostA.ID())
	}
	if !rsvp.Voucher.Expiration.Equal(rsvp.Expiration) {
		t.Fatalf("voucher expiration = %v, reservation expiration = %v", rsvp.Voucher.Expiration, rsvp.Expiration)
	}
	if rsvp.LimitDuration != 300*time.Second || rsvp.LimitData != 1<<20 {
		t.Fatalf("limits duration=%v data=%d, want defaults", rsvp.LimitDuration, rsvp.LimitData)
	}

	ctxC, cancelC := ctxWithTimeout(t, 5*time.Second)
	defer cancelC()
	_, err = circuitv2.Reserve(ctxC, hostC, relayInfo)
	var rerr circuitv2.ReservationError
	if !errors.As(err, &rerr) || rerr.Status != pbv2.Status_PERMISSION_DENIED {
		t.Fatalf("non-allowlisted reserve error = %v, want PERMISSION_DENIED", err)
	}

	allowedCircuit := circuitAddr(t, wsPort, relayID, hostA.ID())
	ctxB, cancelB := ctxWithTimeout(t, 5*time.Second)
	defer cancelB()
	if err := hostB.Connect(ctxB, peerAddrInfo(hostA.ID(), allowedCircuit)); err != nil {
		t.Fatalf("allowlisted relay connect: %v", err)
	}
	conns := hostB.Network().ConnsToPeer(hostA.ID())
	if len(conns) != 1 || !conns[0].Stat().Limited || !strings.Contains(conns[0].RemoteMultiaddr().String(), "/p2p-circuit") {
		t.Fatalf("allowlisted connect not limited circuit: conns=%v", conns)
	}
	_ = hostB.Network().ClosePeer(hostA.ID())

	ctxC2, cancelC2 := ctxWithTimeout(t, 5*time.Second)
	defer cancelC2()
	err = hostC.Connect(ctxC2, peerAddrInfo(hostA.ID(), allowedCircuit))
	if err == nil || !strings.Contains(err.Error(), "PERMISSION_DENIED") {
		t.Fatalf("non-allowlisted source dial error = %v, want PERMISSION_DENIED", err)
	}

	ctxB2, cancelB2 := ctxWithTimeout(t, 5*time.Second)
	defer cancelB2()
	err = hostB.Connect(ctxB2, peerAddrInfo(hostD.ID(), circuitAddr(t, wsPort, relayID, hostD.ID())))
	if err == nil || !strings.Contains(err.Error(), "PERMISSION_DENIED") {
		t.Fatalf("non-allowlisted destination dial error = %v, want PERMISSION_DENIED", err)
	}

	ctxB3, cancelB3 := ctxWithTimeout(t, 5*time.Second)
	defer cancelB3()
	err = hostB.Connect(ctxB3, peerAddrInfo(hostE.ID(), circuitAddr(t, wsPort, relayID, hostE.ID())))
	if err == nil || !strings.Contains(err.Error(), "NO_RESERVATION") {
		t.Fatalf("unreserved target dial error = %v, want NO_RESERVATION", err)
	}

	stream, err := hostB.NewStream(ctxB3, relayID, proto.ProtoIDv2Hop)
	if err != nil {
		t.Fatalf("open hop stream: %v", err)
	}
	defer stream.Close()
	rd := util.NewDelimitedReader(stream, 4096)
	defer rd.Close()
	wr := util.NewDelimitedWriter(stream)
	var msg pbv2.HopMessage
	msg.Type = pbv2.HopMessage_CONNECT.Enum()
	msg.Peer = &pbv2.Peer{Id: []byte{0xff, 0xff}}
	if err := wr.WriteMsg(&msg); err != nil {
		t.Fatalf("write malformed connect: %v", err)
	}
	var resp pbv2.HopMessage
	if err := rd.ReadMsg(&resp); err != nil {
		t.Fatalf("read malformed response: %v", err)
	}
	if resp.GetStatus() != pbv2.Status_MALFORMED_MESSAGE {
		t.Fatalf("malformed target status = %v, want MALFORMED_MESSAGE", resp.GetStatus())
	}
	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d", code)
	}
}
