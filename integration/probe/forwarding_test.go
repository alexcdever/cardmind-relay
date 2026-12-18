package probe_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"
)

const syntheticPayloadMarker = "CARDMIND-P04-PROBE-SYNTHETIC"

func TestRelayOnlyProbeForwardingJSONMetricsAndNoLeak(t *testing.T) {
	probeBin := probeBinary(t)
	svcBin := serviceBinary(t)
	dir := newPrivateDir(t)
	svcKey, relayID, _ := keygenIdentity(t, probeBin, dir, "svc")
	keyA, peerA, keyDataA := keygenIdentity(t, probeBin, dir, "a")
	keyB, peerB, keyDataB := keygenIdentity(t, probeBin, dir, "b")
	ca := newTestCA(t, dir, "ca")
	cert := ca.issue(t, "relay.example.com")

	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeServiceConfig(t, dir, wsPort, mgmtPort, svcKey, []string{peerA, peerB})
	svc := startProc(t, svcBin, nil, "serve", "-config", cfgPath)
	waitHealthz(t, mgmtPort, relayID)

	proxy := startWSSProxy(t, cert, wsPort, "relay.example.com")
	before := serviceMetrics(t, mgmtPort)
	if before["cardmind_relay_reservations_total"] != 0 || before["cardmind_relay_forwarded_connections_total"] != 0 || before["cardmind_relay_forwarded_bytes_total"] != 0 {
		t.Fatalf("initial metrics not zero: %v", before)
	}
	if line := rawTLSExchange(t, proxy.frontPort, ca, "relay.example.com", "GET / HTTP/1.1\r\nHost: relay.example.com\r\nConnection: close\r\n\r\n"); !strings.HasPrefix(line, "HTTP/1.1 404 ") {
		t.Fatalf("non-WS GET / got %q, want 404", line)
	}
	if _, dials, _, upgrades, _, _ := proxy.snapshot(); dials != 0 || upgrades != 0 {
		t.Fatalf("proxy forwarded non-WS request: dials=%d upgrades=%d", dials, upgrades)
	}

	relayAddr := fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", proxy.frontPort, relayID)
	probeEnv := probeEnvWithBogusProxies()
	listener := startProc(t, probeBin, probeEnv, "listen", "-key", keyA, "-peer", peerB, "-relay", relayAddr, "-ca", ca.path, "-timeout", "12s")
	readyJSON, _ := waitReadyEvent(t, listener, 6*time.Second)
	if readyJSON["event"] != "ready" || readyJSON["peer"] != peerA || readyJSON["relay"] != relayID {
		t.Fatalf("bad ready event: %v", readyJSON)
	}
	mid := serviceMetrics(t, mgmtPort)
	if mid["cardmind_relay_reservations_total"] != 1 || mid["cardmind_relay_reservations_active"] != 1 {
		t.Fatalf("reservation metrics = %v", mid)
	}
	if mid["cardmind_relay_forwarded_connections_total"] != 0 || mid["cardmind_relay_forwarded_bytes_total"] != 0 || mid["cardmind_relay_forwarded_bytes_source_to_destination_total"] != 0 || mid["cardmind_relay_forwarded_bytes_destination_to_source_total"] != 0 {
		t.Fatalf("forward metrics before dial = %v, want 0", mid)
	}

	dialer := startProc(t, probeBin, probeEnv, "dial", "-key", keyB, "-peer", peerA, "-relay", relayAddr, "-ca", ca.path, "-timeout", "12s", "-bytes", "2048")
	dialCode := dialer.waitExit(t, 14*time.Second)
	listenCode := listener.waitExit(t, 14*time.Second)
	if dialCode != 0 || listenCode != 0 {
		t.Fatalf("exit codes dial=%d listen=%d\ndial stdout=%q stderr=%q\nlisten stdout=%q stderr=%q", dialCode, listenCode, dialer.stdout.String(), dialer.stderr.String(), listener.stdout.String(), listener.stderr.String())
	}

	listenLines := parseAllJSONLines(t, listener.stdout.String(), "listen")
	if len(listenLines) < 2 || listenLines[0]["event"] != "ready" {
		t.Fatalf("listener stdout lines = %v", listenLines)
	}
	listenResult := listenLines[len(listenLines)-1]
	dialResult := lastJSONResult(t, dialer.stdout.String(), "dial")

	checkResult := func(label string, res map[string]any, localPeer, remotePeer string) (sent, received, echoed float64) {
		t.Helper()
		wantRawTransport, wantRawSecurity := "p2p-circuit", ""
		if label == "listen" {
			wantRawTransport, wantRawSecurity = "tcp", "/noise"
		}
		if res["role"] != label {
			t.Fatalf("%s role = %v", label, res["role"])
		}
		if res["peer"] != localPeer || res["remote_peer"] != remotePeer || res["relay"] != relayID {
			t.Fatalf("%s peer fields = %v", label, res)
		}
		if res["path"] != "/p2p-circuit" {
			t.Fatalf("%s path = %v", label, res["path"])
		}
		if res["limited"] != true || res["verified"] != true {
			t.Fatalf("%s limited/verified = %v/%v", label, res["limited"], res["verified"])
		}
		if res["transport"] != "p2p-circuit" {
			t.Fatalf("%s transport = %v", label, res["transport"])
		}
		if res["security"] != "/noise" {
			t.Fatalf("%s security = %v", label, res["security"])
		}
		rawTransport, ok := res["connstate_transport"].(string)
		if !ok || rawTransport != wantRawTransport {
			t.Fatalf("%s connstate_transport = %v, want %q", label, res["connstate_transport"], wantRawTransport)
		}
		rawSecurity, ok := res["connstate_security"].(string)
		if !ok || rawSecurity != wantRawSecurity {
			t.Fatalf("%s connstate_security = %v, want %q", label, res["connstate_security"], wantRawSecurity)
		}
		addrs, ok := res["listen_addrs"].([]any)
		if !ok || len(addrs) != 0 {
			t.Fatalf("%s listen_addrs = %v, want empty", label, res["listen_addrs"])
		}
		sent, _ = res["sent_bytes"].(float64)
		received, _ = res["received_bytes"].(float64)
		echoed, _ = res["echoed_bytes"].(float64)
		if sent <= 0 || received <= 0 || echoed <= 0 {
			t.Fatalf("%s byte fields invalid: sent=%v received=%v echoed=%v", label, sent, received, echoed)
		}
		return sent, received, echoed
	}
	listenSent, listenRecv, listenEcho := checkResult("listen", listenResult, peerA, peerB)
	dialSent, dialRecv, dialEcho := checkResult("dial", dialResult, peerB, peerA)
	if dialSent != 2048 {
		t.Fatalf("dial sent_bytes = %v, want 2048", dialSent)
	}
	if listenRecv != dialSent {
		t.Fatalf("listen received_bytes = %v, want %v", listenRecv, dialSent)
	}
	if listenSent == dialSent {
		t.Fatalf("payload sizes must differ: listen sent=%v dial sent=%v", listenSent, dialSent)
	}
	if dialRecv != listenSent {
		t.Fatalf("dial received_bytes = %v, want %v", dialRecv, listenSent)
	}
	if listenEcho != dialSent || dialEcho != listenSent {
		t.Fatalf("echoed bytes listen=%v dial=%v, want %v/%v", listenEcho, dialEcho, dialSent, listenSent)
	}
	for _, label := range []string{"listen", "dial"} {
		res := listenResult
		if label == "dial" {
			res = dialResult
		}
		if _, ok := res["voucher"]; ok {
			t.Fatalf("%s result includes voucher field: %v", label, res)
		}
	}
	for label, raw := range map[string]string{"listen": listener.stdout.String() + listener.stderr.String(), "dial": dialer.stdout.String() + dialer.stderr.String()} {
		lower := strings.ToLower(raw)
		if !strings.Contains(raw, "p2p-circuit") || !strings.Contains(lower, "limited") || !strings.Contains(lower, "true") {
			t.Fatalf("%s output missing proof tokens: %q", label, raw)
		}
		if strings.Contains(raw, syntheticPayloadMarker) {
			t.Fatalf("%s output leaked synthetic payload marker", label)
		}
		if strings.Contains(raw, `"voucher":`) {
			t.Fatalf("%s output includes voucher field: %q", label, raw)
		}
	}
	assertNoKeyLeak(t, keyDataA, listener.stdout.String(), listener.stderr.String())
	assertNoKeyLeak(t, keyDataB, dialer.stdout.String(), dialer.stderr.String())
	assertNoKeyLeak(t, keyDataA, dialer.stdout.String(), dialer.stderr.String())
	assertNoKeyLeak(t, keyDataB, listener.stdout.String(), listener.stderr.String())

	deadline := time.Now().Add(3 * time.Second)
	var after map[string]int64
	for {
		after = serviceMetrics(t, mgmtPort)
		if after["cardmind_relay_reservations_active"] == 0 && after["cardmind_relay_forwarded_circuits_active"] == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("metrics did not settle after probe exit: %v", after)
		}
		time.Sleep(25 * time.Millisecond)
	}
	allowed := map[string]bool{
		"cardmind_relay_reservations_total":                          true,
		"cardmind_relay_reservations_active":                         true,
		"cardmind_relay_forwarded_connections_total":                 true,
		"cardmind_relay_forwarded_circuits_active":                   true,
		"cardmind_relay_forwarded_bytes_total":                       true,
		"cardmind_relay_forwarded_bytes_source_to_destination_total": true,
		"cardmind_relay_forwarded_bytes_destination_to_source_total": true,
	}
	for key, beforeVal := range before {
		if after[key] != beforeVal && !allowed[key] {
			t.Fatalf("unexpected metric change %s: %d -> %d", key, beforeVal, after[key])
		}
	}
	if after["cardmind_relay_reservations_total"] != 1 {
		t.Fatalf("reservations_total = %d, want 1", after["cardmind_relay_reservations_total"])
	}
	if after["cardmind_relay_forwarded_connections_total"] != 1 {
		t.Fatalf("forwarded_connections_total = %d, want 1", after["cardmind_relay_forwarded_connections_total"])
	}
	s2d := after["cardmind_relay_forwarded_bytes_source_to_destination_total"]
	d2s := after["cardmind_relay_forwarded_bytes_destination_to_source_total"]
	total := after["cardmind_relay_forwarded_bytes_total"]
	if s2d <= 0 || d2s <= 0 || total != s2d+d2s {
		t.Fatalf("directional bytes s2d=%d d2s=%d total=%d", s2d, d2s, total)
	}
	minBytes := int64(2 * (2048 + int(listenSent)))
	if total < minBytes {
		t.Fatalf("forwarded_bytes_total = %d, want at least %d", total, minBytes)
	}
	if after["cardmind_relay_reservations_rejected_total"] != 0 || after["cardmind_relay_forwarded_connections_rejected_total"] != 0 {
		t.Fatalf("rejection counters changed: %v", after)
	}

	snis, dials, rejected, upgrades, fwd, backendPaths := proxy.snapshot()
	if dials < 2 || upgrades < 2 || len(fwd) < 2 || rejected != 1 {
		t.Fatalf("proxy state snis=%v dials=%d rejected=%d upgrades=%d fwd=%v backend=%v", snis, dials, rejected, upgrades, fwd, backendPaths)
	}
	for _, s := range snis {
		if s != "relay.example.com" {
			t.Fatalf("unexpected SNI %q, all=%v", s, snis)
		}
	}
	for _, p := range append(append([]string(nil), fwd...), backendPaths...) {
		if p != "/" {
			t.Fatalf("proxy path %q, want /", p)
		}
	}

	serviceLogs := svc.stdout.String() + svc.stderr.String()
	if code := svc.stop(t); code != 0 {
		t.Fatalf("service stop = %d stderr=%q", code, svc.stderr.String())
	}
	assertEmptyDir(t, svc.workDir, "service work")
	assertEmptyDir(t, svc.tmpDir, "service tmp")
	assertEmptyDir(t, listener.workDir, "listener work")
	assertEmptyDir(t, listener.tmpDir, "listener tmp")
	assertEmptyDir(t, dialer.workDir, "dialer work")
	assertEmptyDir(t, dialer.tmpDir, "dialer tmp")
	needles := [][]byte{
		[]byte(syntheticPayloadMarker),
		keyDataA, []byte(hex.EncodeToString(keyDataA)), []byte(base64.StdEncoding.EncodeToString(keyDataA)),
		keyDataB, []byte(hex.EncodeToString(keyDataB)), []byte(base64.StdEncoding.EncodeToString(keyDataB)),
	}
	for _, raw := range []string{serviceLogs, listener.stdout.String(), listener.stderr.String(), dialer.stdout.String(), dialer.stderr.String()} {
		for _, needle := range needles {
			if len(needle) > 0 && bytes.Contains([]byte(raw), needle) {
				t.Fatalf("output leaked sensitive or synthetic marker bytes")
			}
		}
	}
}
