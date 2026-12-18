package relay_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/network"
	circuitv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
)

const (
	metricBytesTotal = "cardmind_relay_forwarded_bytes_total"
	metricBytesS2D   = "cardmind_relay_forwarded_bytes_source_to_destination_total"
	metricBytesD2S   = "cardmind_relay_forwarded_bytes_destination_to_source_total"
)

func requireMetric(t *testing.T, values map[string]int64, key string) int64 {
	t.Helper()
	v, ok := values[key]
	if !ok {
		t.Fatalf("metrics missing %s: %v", key, values)
	}
	return v
}

func assertOnlyByteMetricsChanged(t *testing.T, before, after map[string]int64) {
	t.Helper()
	allowed := map[string]bool{metricBytesTotal: true, metricBytesS2D: true, metricBytesD2S: true}
	for key, oldValue := range before {
		if after[key] != oldValue && !allowed[key] {
			t.Fatalf("unexpected non-byte metric change %s: %d -> %d", key, oldValue, after[key])
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			t.Fatalf("unexpected new metric %s", key)
		}
	}
}

func assertReservationMetricsUnchanged(t *testing.T, baseline, current map[string]int64) {
	t.Helper()
	for _, key := range []string{
		"cardmind_relay_reservations_total",
		"cardmind_relay_reservations_active",
		"cardmind_relay_reservations_rejected_total",
		"cardmind_relay_active",
		"cardmind_relay_forwarded_connections_total",
		"cardmind_relay_forwarded_circuits_active",
		"cardmind_relay_forwarded_connections_rejected_total",
	} {
		if current[key] != baseline[key] {
			t.Fatalf("non-data metric %s changed: %d -> %d", key, baseline[key], current[key])
		}
	}
}

func TestForwardedBytesDirectionalMetricsRealHosts(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	keyPath, relayIDText := initRelayKey(t, bin, dir)
	relayID, err := peerDecode(relayIDText)
	if err != nil {
		t.Fatal(err)
	}
	hostA := newWSTestHost(t) // destination (reserved peer)
	hostB := newWSTestHost(t) // source (dialing peer)
	proc, wsPort, _, metricsURL := startRelayWithLimits(t, bin, dir, keyPath, []string{hostA.ID().String(), hostB.ID().String()}, nil)
	defer proc.stop(t)

	ctxA, cancelA := ctxWithTimeout(t, 5*time.Second)
	if _, err := circuitv2.Reserve(ctxA, hostA, relayAddrInfo(t, wsPort, relayID)); err != nil {
		t.Fatalf("reserve A: %v", err)
	}
	cancelA()
	ctxB, cancelB := ctxWithTimeout(t, 5*time.Second)
	if err := hostB.Connect(ctxB, peerAddrInfo(hostA.ID(), circuitAddr(t, wsPort, relayID, hostA.ID()))); err != nil {
		t.Fatalf("connect B->A: %v", err)
	}
	cancelB()
	waitMetric(t, metricsURL, "cardmind_relay_forwarded_circuits_active", 1, 2*time.Second)

	markerB := "P07-DIRECTION-S2D-MARKER"
	markerA := "P07-DIRECTION-D2S-MARKER"
	payloadB := append([]byte(markerB), make([]byte, 8192)...)
	payloadA := append([]byte(markerA), make([]byte, 16384)...)
	if _, err := rand.Read(payloadB[len(markerB):]); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(payloadA[len(markerA):]); err != nil {
		t.Fatal(err)
	}

	const sinkProto = "/cardmind/p07/sink/1.0.0"
	sinkRecv := make(chan []byte, 1)
	hostA.SetStreamHandler(sinkProto, func(s network.Stream) {
		defer s.Close()
		got, err := readFrame(s)
		if err != nil {
			return
		}
		sinkRecv <- got
	})
	const sendProto = "/cardmind/p07/send/1.0.0"
	hostA.SetStreamHandler(sendProto, func(s network.Stream) {
		defer s.Close()
		_ = writeFrame(s, payloadA)
	})

	baseline := scrapeMetrics(t, metricsURL)
	baselineTotal := requireMetric(t, baseline, metricBytesTotal)
	baselineS2D := requireMetric(t, baseline, metricBytesS2D)
	baselineD2S := requireMetric(t, baseline, metricBytesD2S)
	if baselineTotal != baselineS2D+baselineD2S {
		t.Fatalf("baseline total %d != %d + %d", baselineTotal, baselineS2D, baselineD2S)
	}

	// Phase 1: source B sends a medium frame to destination A; no application data flows back.
	ctx1, cancel1 := ctxWithTimeout(t, 5*time.Second)
	sink, err := hostB.NewStream(network.WithAllowLimitedConn(ctx1, "p07-sink"), hostA.ID(), sinkProto)
	if err != nil {
		t.Fatalf("open sink stream: %v", err)
	}
	if err := writeFrame(sink, payloadB); err != nil {
		t.Fatalf("write payloadB: %v", err)
	}
	_ = sink.Close()
	cancel1()
	select {
	case got := <-sinkRecv:
		if !bytes.Equal(got, payloadB) {
			t.Fatal("A received payloadB differs byte-for-byte")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("A did not receive payloadB")
	}
	after1 := scrapeMetrics(t, metricsURL)
	total1 := requireMetric(t, after1, metricBytesTotal)
	s2d1 := requireMetric(t, after1, metricBytesS2D)
	d2s1 := requireMetric(t, after1, metricBytesD2S)
	assertOnlyByteMetricsChanged(t, baseline, after1)
	assertReservationMetricsUnchanged(t, baseline, after1)
	if total1 != s2d1+d2s1 {
		t.Fatalf("phase1 total %d != s2d %d + d2s %d", total1, s2d1, d2s1)
	}
	deltaTotal1, deltaS2D1, deltaD2S1 := total1-baselineTotal, s2d1-baselineS2D, d2s1-baselineD2S
	if deltaS2D1 < int64(len(payloadB)) {
		t.Fatalf("phase1 source->destination delta %d < payload %d", deltaS2D1, len(payloadB))
	}
	if deltaS2D1 <= deltaD2S1 {
		t.Fatalf("phase1 direction not separated: s2d delta %d, d2s delta %d", deltaS2D1, deltaD2S1)
	}
	if deltaTotal1 != deltaS2D1+deltaD2S1 {
		t.Fatalf("phase1 total delta %d != s2d %d + d2s %d", deltaTotal1, deltaS2D1, deltaD2S1)
	}

	// Phase 2: destination A sends a larger frame to source B; B only reads.
	ctx2, cancel2 := ctxWithTimeout(t, 5*time.Second)
	sendStream, err := hostB.NewStream(network.WithAllowLimitedConn(ctx2, "p07-send"), hostA.ID(), sendProto)
	if err != nil {
		t.Fatalf("open send stream: %v", err)
	}
	gotA, err := readFrame(sendStream)
	if err != nil {
		t.Fatalf("read payloadA: %v", err)
	}
	_ = sendStream.Close()
	cancel2()
	if !bytes.Equal(gotA, payloadA) {
		t.Fatal("B received payloadA differs byte-for-byte")
	}
	after2 := scrapeMetrics(t, metricsURL)
	total2 := requireMetric(t, after2, metricBytesTotal)
	s2d2 := requireMetric(t, after2, metricBytesS2D)
	d2s2 := requireMetric(t, after2, metricBytesD2S)
	assertOnlyByteMetricsChanged(t, after1, after2)
	assertReservationMetricsUnchanged(t, baseline, after2)
	if total2 != s2d2+d2s2 {
		t.Fatalf("phase2 total %d != s2d %d + d2s %d", total2, s2d2, d2s2)
	}
	deltaTotal2, deltaS2D2, deltaD2S2 := total2-total1, s2d2-s2d1, d2s2-d2s1
	if deltaD2S2 < int64(len(payloadA)) {
		t.Fatalf("phase2 destination->source delta %d < payload %d", deltaD2S2, len(payloadA))
	}
	if deltaD2S2 <= deltaS2D2 {
		t.Fatalf("phase2 direction not separated: d2s delta %d, s2d delta %d", deltaD2S2, deltaS2D2)
	}
	if deltaTotal2 != deltaS2D2+deltaD2S2 {
		t.Fatalf("phase2 total delta %d != s2d %d + d2s %d", deltaTotal2, deltaS2D2, deltaD2S2)
	}
	if total2-baselineTotal != (s2d2-baselineS2D)+(d2s2-baselineD2S) {
		t.Fatalf("cumulative total delta %d != directional deltas %d + %d", total2-baselineTotal, s2d2-baselineS2D, d2s2-baselineD2S)
	}

	status, metricsBody := httpGetStatus(t, metricsURL)
	if status != http.StatusOK {
		t.Fatalf("final metrics status = %d", status)
	}
	payloadNeedles := [][]byte{
		payloadA, payloadB,
		[]byte(base64.StdEncoding.EncodeToString(payloadA)),
		[]byte(base64.StdEncoding.EncodeToString(payloadB)),
		[]byte(hex.EncodeToString(payloadA)),
		[]byte(hex.EncodeToString(payloadB)),
	}
	for _, needle := range payloadNeedles {
		if bytes.Contains([]byte(metricsBody), needle) {
			t.Fatal("metrics body recorded payload bytes")
		}
	}
	fmt.Println("directional metrics verified", baseline, after1, after2)

	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d, stderr=%q", code, proc.stderr.String())
	}
	logs := proc.stdout.String() + proc.stderr.String()
	for _, needle := range payloadNeedles {
		if strings.Contains(logs, string(needle)) {
			t.Fatal("service log recorded payload bytes")
		}
	}
	assertNoFiles(t, proc.workDir)
	assertNoFiles(t, proc.tmpDir)
	scanTreeForNeedles(t, dir, payloadNeedles)
}
