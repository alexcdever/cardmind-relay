package relay_test

import (
	"bytes"
	"errors"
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
	"github.com/libp2p/go-libp2p/p2p/net/swarm"
	circuitv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
)

func startRelayWithLimits(t *testing.T, bin, dir, keyPath string, peers []string, limits map[string]any) (*serveProc, int, int, string) {
	t.Helper()
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfigWithLimits(t, dir, wsPort, mgmtPort, keyPath, peers, limits)
	proc := startServe(t, bin, cfgPath)
	waitHealthz(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort), 10*time.Second)
	return proc, wsPort, mgmtPort, fmt.Sprintf("http://127.0.0.1:%d/metrics", mgmtPort)
}

func scrapeMetrics(t *testing.T, url string) map[string]int64 {
	t.Helper()
	code, body := httpGetStatus(t, url)
	if code != http.StatusOK {
		t.Fatalf("metrics status = %d", code)
	}
	return parseMetricsText(t, body)
}

func waitMetric(t *testing.T, url, key string, want int64, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		got := scrapeMetrics(t, url)
		if got[key] == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("metric %s = %d, want %d; all=%v", key, got[key], want, got)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func initRelayKey(t *testing.T, bin, dir string) (string, string) {
	t.Helper()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	out, errOut, code := runCLI(t, bin, "init", "-key", keyPath)
	if code != 0 {
		t.Fatalf("init failed: %d %s", code, errOut)
	}
	return keyPath, strings.TrimSpace(out)
}

func TestDefaultLimitsExposedInMetrics(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, _ := initRelayKey(t, bin, dir)
	host := newWSTestHost(t)
	proc, _, _, metricsURL := startRelayWithLimits(t, bin, dir, keyPath, []string{host.ID().String()}, nil)
	defer proc.stop(t)
	got := scrapeMetrics(t, metricsURL)
	want := map[string]int64{
		"cardmind_relay_limit_reservations":             16,
		"cardmind_relay_limit_circuits_per_peer":        2,
		"cardmind_relay_limit_circuit_duration_seconds": 300,
		"cardmind_relay_limit_circuit_bytes":            1 << 20,
		"cardmind_relay_limit_buffer_size":              2048,
		"cardmind_relay_limit_max_streams":              64,
		"cardmind_relay_limit_max_connections":          32,
		"cardmind_relay_limit_max_memory_bytes":         32 << 20,
	}
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("default metric %s = %d, want %d", key, got[key], value)
		}
	}
}

func TestReservationLimitsBoundAndRecover(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, relayIDText := initRelayKey(t, bin, dir)
	relayID, err := peerDecode(relayIDText)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		limits map[string]any
	}{
		{"max reservations", map[string]any{"max_reservations": 1, "max_reservations_per_ip": 8}},
		{"max reservations per ip", map[string]any{"max_reservations": 8, "max_reservations_per_ip": 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hostA := newWSTestHost(t)
			hostB := newWSTestHost(t)
			proc, wsPort, mgmtPort, metricsURL := startRelayWithLimits(t, bin, dir, keyPath, []string{hostA.ID().String(), hostB.ID().String()}, tc.limits)
			defer proc.stop(t)
			_ = mgmtPort
			relayInfo := relayAddrInfo(t, wsPort, relayID)
			ctxA, cancelA := ctxWithTimeout(t, 5*time.Second)
			defer cancelA()
			if _, err := circuitv2.Reserve(ctxA, hostA, relayInfo); err != nil {
				t.Fatalf("A reserve: %v", err)
			}
			waitMetric(t, metricsURL, "cardmind_relay_reservations_active", 1, 2*time.Second)
			ctxB, cancelB := ctxWithTimeout(t, 5*time.Second)
			defer cancelB()
			_, err := circuitv2.Reserve(ctxB, hostB, relayInfo)
			var rerr circuitv2.ReservationError
			if !errors.As(err, &rerr) || rerr.Status != pbv2.Status_RESERVATION_REFUSED {
				t.Fatalf("B over-limit reserve error = %v, want RESERVATION_REFUSED", err)
			}
			if got := scrapeMetrics(t, metricsURL)["cardmind_relay_reservations_rejected_total"]; got < 1 {
				t.Fatalf("reservations_rejected_total = %d, want >=1", got)
			}
			_ = hostA.Network().ClosePeer(relayID)
			waitMetric(t, metricsURL, "cardmind_relay_reservations_active", 0, 3*time.Second)
			ctxB2, cancelB2 := ctxWithTimeout(t, 5*time.Second)
			defer cancelB2()
			if _, err := circuitv2.Reserve(ctxB2, hostB, relayInfo); err != nil {
				t.Fatalf("B recovery reserve: %v", err)
			}
			waitMetric(t, metricsURL, "cardmind_relay_reservations_active", 1, 2*time.Second)
			if code := proc.stop(t); code != 0 {
				t.Fatalf("serve exit = %d", code)
			}
		})
	}
}

func TestCircuitConcurrencyLimitsBoundAndRecover(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, relayIDText := initRelayKey(t, bin, dir)
	relayID, err := peerDecode(relayIDText)
	if err != nil {
		t.Fatal(err)
	}
	hostA := newWSTestHost(t)
	hostE := newWSTestHost(t)
	hostB := newWSTestHost(t)
	hostC := newWSTestHost(t)
	peers := []string{hostA.ID().String(), hostE.ID().String(), hostB.ID().String(), hostC.ID().String()}
	proc, wsPort, _, metricsURL := startRelayWithLimits(t, bin, dir, keyPath, peers, map[string]any{"max_circuits_per_peer": 1})
	defer proc.stop(t)
	for _, h := range []host.Host{hostA, hostE} {
		ctx, cancel := ctxWithTimeout(t, 5*time.Second)
		_, err := circuitv2.Reserve(ctx, h, relayAddrInfo(t, wsPort, relayID))
		cancel()
		if err != nil {
			t.Fatalf("reserve: %v", err)
		}
	}
	ctx, cancel := ctxWithTimeout(t, 5*time.Second)
	defer cancel()
	if err := hostB.Connect(ctx, peerAddrInfo(hostA.ID(), circuitAddr(t, wsPort, relayID, hostA.ID()))); err != nil {
		t.Fatalf("B->A connect: %v", err)
	}
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 1, 2*time.Second)

	ctxC, cancelC := ctxWithTimeout(t, 5*time.Second)
	defer cancelC()
	err = hostC.Connect(ctxC, peerAddrInfo(hostA.ID(), circuitAddr(t, wsPort, relayID, hostA.ID())))
	if err == nil || !strings.Contains(err.Error(), "RESOURCE_LIMIT_EXCEEDED") {
		t.Fatalf("C->A over-limit error = %v, want RESOURCE_LIMIT_EXCEEDED", err)
	}
	ctxB2, cancelB2 := ctxWithTimeout(t, 5*time.Second)
	defer cancelB2()
	err = hostB.Connect(ctxB2, peerAddrInfo(hostE.ID(), circuitAddr(t, wsPort, relayID, hostE.ID())))
	if err == nil || !strings.Contains(err.Error(), "RESOURCE_LIMIT_EXCEEDED") {
		t.Fatalf("B->E over-limit error = %v, want RESOURCE_LIMIT_EXCEEDED", err)
	}
	_ = hostB.Network().ClosePeer(hostA.ID())
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 0, 3*time.Second)

	// The B source slot and C destination slot are released, so both pairs recover.
	hostC.Network().(*swarm.Swarm).Backoff().Clear(hostA.ID())
	hostB.Network().(*swarm.Swarm).Backoff().Clear(hostE.ID())
	if err := hostC.Connect(ctxC, peerAddrInfo(hostA.ID(), circuitAddr(t, wsPort, relayID, hostA.ID()))); err != nil {
		t.Fatalf("C->A recovery connect: %v", err)
	}
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 1, 2*time.Second)
	_ = hostC.Network().ClosePeer(hostA.ID())
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 0, 3*time.Second)
	if err := hostB.Connect(ctxB2, peerAddrInfo(hostE.ID(), circuitAddr(t, wsPort, relayID, hostE.ID()))); err != nil {
		t.Fatalf("B->E recovery connect: %v", err)
	}
	_ = hostB.Network().ClosePeer(hostE.ID())
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 0, 3*time.Second)
	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d", code)
	}
}

func TestCircuitTrafficLimitBoundsAndRecovers(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, relayIDText := initRelayKey(t, bin, dir)
	relayID, err := peerDecode(relayIDText)
	if err != nil {
		t.Fatal(err)
	}
	hostA := newWSTestHost(t)
	hostB := newWSTestHost(t)
	proc, wsPort, _, metricsURL := startRelayWithLimits(t, bin, dir, keyPath, []string{hostA.ID().String(), hostB.ID().String()}, map[string]any{"circuit_bytes": 32768, "max_circuits_per_peer": 4})
	defer proc.stop(t)
	ctxR, cancelR := ctxWithTimeout(t, 5*time.Second)
	if _, err := circuitv2.Reserve(ctxR, hostA, relayAddrInfo(t, wsPort, relayID)); err != nil {
		t.Fatalf("reserve A: %v", err)
	}
	cancelR()

	overflowCount := make(chan int, 1)
	hostA.SetStreamHandler("/cardmind/p06/overflow/1.0.0", func(s network.Stream) {
		defer s.Close()
		n, _ := io.Copy(io.Discard, s)
		overflowCount <- int(n)
	})
	hostA.SetStreamHandler("/cardmind/p06/ping/1.0.0", func(s network.Stream) {
		defer s.Close()
		_ = s.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := readFrame(s); err != nil {
			return
		}
		_ = writeFrame(s, []byte("pong-ok"))
	})

	ctxB, cancelB := ctxWithTimeout(t, 5*time.Second)
	defer cancelB()
	circuit := circuitAddr(t, wsPort, relayID, hostA.ID())
	if err := hostB.Connect(ctxB, peerAddrInfo(hostA.ID(), circuit)); err != nil {
		t.Fatalf("B->A connect: %v", err)
	}
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 1, 2*time.Second)
	bytesBefore := scrapeMetrics(t, metricsURL)["cardmind_relay_forwarded_bytes_total"]

	stream, err := hostB.NewStream(network.WithAllowLimitedConn(ctxB, "p06-overflow"), hostA.ID(), "/cardmind/p06/overflow/1.0.0")
	if err != nil {
		t.Fatalf("open overflow stream: %v", err)
	}
	large := bytes.Repeat([]byte{0x5a}, 128<<10)
	_ = stream.SetWriteDeadline(time.Now().Add(1 * time.Second))
	_, _ = stream.Write(large)
	_ = stream.Close()
	_ = hostB.Network().ClosePeer(hostA.ID())
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 0, 5*time.Second)
	bytesDelta := scrapeMetrics(t, metricsURL)["cardmind_relay_forwarded_bytes_total"] - bytesBefore
	if bytesDelta <= 0 || bytesDelta > 2*32768 {
		t.Fatalf("overflow forwarded bytes delta = %d, want within (0, 65536]", bytesDelta)
	}
	select {
	case count := <-overflowCount:
		if count > 32768 {
			t.Fatalf("overflow delivered %d app bytes over 32768 bound", count)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("overflow handler did not finish after connection close")
	}
	hostB.Network().(*swarm.Swarm).Backoff().Clear(hostA.ID())

	ctxB2, cancelB2 := ctxWithTimeout(t, 5*time.Second)
	defer cancelB2()
	if err := hostB.Connect(ctxB2, peerAddrInfo(hostA.ID(), circuit)); err != nil {
		t.Fatalf("B recovery connect: %v", err)
	}
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 1, 2*time.Second)
	ping, err := hostB.NewStream(network.WithAllowLimitedConn(ctxB2, "p06-ping"), hostA.ID(), "/cardmind/p06/ping/1.0.0")
	if err != nil {
		t.Fatalf("open recovery stream: %v", err)
	}
	if err := writeFrame(ping, []byte("small-ok")); err != nil {
		t.Fatalf("write recovery: %v", err)
	}
	reply, err := readFrame(ping)
	if err != nil || string(reply) != "pong-ok" {
		t.Fatalf("recovery ping reply = %q err=%v", reply, err)
	}
	_ = ping.Close()
	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d", code)
	}
}

func TestCircuitDurationLimitBoundsAndRecovers(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, relayIDText := initRelayKey(t, bin, dir)
	relayID, err := peerDecode(relayIDText)
	if err != nil {
		t.Fatal(err)
	}
	hostA := newWSTestHost(t)
	hostB := newWSTestHost(t)
	proc, wsPort, _, metricsURL := startRelayWithLimits(t, bin, dir, keyPath, []string{hostA.ID().String(), hostB.ID().String()}, map[string]any{"circuit_duration_seconds": 2, "circuit_bytes": 1 << 20})
	defer proc.stop(t)
	ctxR, cancelR := ctxWithTimeout(t, 5*time.Second)
	if _, err := circuitv2.Reserve(ctxR, hostA, relayAddrInfo(t, wsPort, relayID)); err != nil {
		t.Fatalf("reserve A: %v", err)
	}
	cancelR()
	hostA.SetStreamHandler("/cardmind/p06/ping/1.0.0", func(s network.Stream) {
		defer s.Close()
		_ = s.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, err := readFrame(s); err != nil {
			return
		}
		_ = writeFrame(s, []byte("pong-ok"))
	})
	circuit := circuitAddr(t, wsPort, relayID, hostA.ID())
	ctxB, cancelB := ctxWithTimeout(t, 5*time.Second)
	defer cancelB()
	if err := hostB.Connect(ctxB, peerAddrInfo(hostA.ID(), circuit)); err != nil {
		t.Fatalf("B->A connect: %v", err)
	}
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 1, 2*time.Second)
	ping, err := hostB.NewStream(network.WithAllowLimitedConn(ctxB, "p06-ping"), hostA.ID(), "/cardmind/p06/ping/1.0.0")
	if err != nil {
		t.Fatalf("open ping stream: %v", err)
	}
	if err := writeFrame(ping, []byte("before-expiry")); err != nil {
		t.Fatalf("write ping: %v", err)
	}
	reply, err := readFrame(ping)
	if err != nil || string(reply) != "pong-ok" {
		t.Fatalf("pre-expiry ping reply = %q err=%v", reply, err)
	}
	_ = ping.Close()
	start := time.Now()
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 0, 6*time.Second)
	if elapsed := time.Since(start); elapsed < 1500*time.Millisecond {
		t.Fatalf("circuit closed too early at %v for 2s duration limit", elapsed)
	}
	_ = hostB.Network().ClosePeer(hostA.ID())
	hostB.Network().(*swarm.Swarm).Backoff().Clear(hostA.ID())
	ctxB2, cancelB2 := ctxWithTimeout(t, 5*time.Second)
	defer cancelB2()
	if err := hostB.Connect(ctxB2, peerAddrInfo(hostA.ID(), circuit)); err != nil {
		t.Fatalf("B recovery connect: %v", err)
	}
	ping2, err := hostB.NewStream(network.WithAllowLimitedConn(ctxB2, "p06-ping-recovery"), hostA.ID(), "/cardmind/p06/ping/1.0.0")
	if err != nil {
		t.Fatalf("open recovery ping: %v", err)
	}
	if err := writeFrame(ping2, []byte("after-expiry")); err != nil {
		t.Fatalf("write recovery ping: %v", err)
	}
	reply2, err := readFrame(ping2)
	if err != nil || string(reply2) != "pong-ok" {
		t.Fatalf("recovery ping reply = %q err=%v", reply2, err)
	}
	_ = ping2.Close()
	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d", code)
	}
}
