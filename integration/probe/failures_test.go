package probe_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

type probeStack struct {
	probeBin string
	svcBin   string
	dir      string
	relayID  string
	svcKey   string
	keyA     string
	peerA    string
	keyAraw  []byte
	keyB     string
	peerB    string
	keyBraw  []byte
	keyC     string
	peerC    string
	ca       *testCA
	ca2      *testCA
	ca1Path  string
	ca2Path  string
	wsPort   int
	mgmtPort int
	svc      *proc
	proxy    *wssProxy
	relay    string
}

func startProbeStack(t *testing.T, allowed []string) *probeStack {
	t.Helper()
	s := &probeStack{
		probeBin: probeBinary(t),
		svcBin:   serviceBinary(t),
		dir:      newPrivateDir(t),
	}
	s.svcKey, s.relayID, _ = keygenIdentity(t, s.probeBin, s.dir, "svc")
	s.keyA, s.peerA, s.keyAraw = keygenIdentity(t, s.probeBin, s.dir, "a")
	s.keyB, s.peerB, s.keyBraw = keygenIdentity(t, s.probeBin, s.dir, "b")
	s.keyC, s.peerC, _ = keygenIdentity(t, s.probeBin, s.dir, "c")
	s.ca = newTestCA(t, s.dir, "ca1")
	s.ca2 = newTestCA(t, s.dir, "ca2")
	s.ca1Path, s.ca2Path = s.ca.path, s.ca2.path
	if len(allowed) == 0 {
		allowed = []string{s.peerA, s.peerB}
	}
	s.wsPort, s.mgmtPort = freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeServiceConfig(t, s.dir, s.wsPort, s.mgmtPort, s.svcKey, allowed)
	s.svc = startProc(t, s.svcBin, nil, "serve", "-config", cfgPath)
	waitHealthz(t, s.mgmtPort, s.relayID)
	cert := s.ca.issue(t, "relay.example.com")
	s.proxy = startWSSProxy(t, cert, s.wsPort, "relay.example.com")
	s.relay = fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", s.proxy.frontPort, s.relayID)
	t.Cleanup(func() {
		_ = s.svc.stop(t)
	})
	return s
}

func assertFailureResult(t *testing.T, label string, res cliResult, keyRaw []byte) {
	t.Helper()
	if res.code != 1 {
		t.Fatalf("%s exit = %d, want 1; stdout=%q stderr=%q", label, res.code, res.stdout, res.stderr)
	}
	if res.stderr == "" {
		t.Fatalf("%s wrote no stderr", label)
	}
	requireNoSuccessJSON(t, res.stdout)
	assertNoKeyLeak(t, keyRaw, res.stdout, res.stderr)
}

func TestListenerDetectsRelayDisconnectPromptly(t *testing.T) {
	s := startProbeStack(t, nil)
	listener := startProc(t, s.probeBin, nil, "listen", "-key", s.keyA, "-peer", s.peerB, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "15s")
	if _, _ = waitReadyEvent(t, listener, 6*time.Second); false {
		t.Fatal("unreachable")
	}
	if code := s.svc.stop(t); code != 0 {
		t.Fatalf("service stop = %d", code)
	}
	start := time.Now()
	code := listener.waitExit(t, 4*time.Second)
	elapsed := time.Since(start)
	if code != 1 {
		t.Fatalf("listener after relay disconnect exit = %d, want 1 (elapsed %s, stdout=%q stderr=%q)", code, elapsed, listener.stdout.String(), listener.stderr.String())
	}
	if elapsed > 3*time.Second {
		t.Fatalf("listener took %s to exit after relay disconnect", elapsed)
	}
	requireNoSuccessJSON(t, listener.stdout.String())
	assertNoKeyLeak(t, s.keyAraw, listener.stdout.String(), listener.stderr.String())
}

func TestRelayNotRunningFailsBothEndpoints(t *testing.T) {
	s := startProbeStack(t, nil)
	// Stop the service so nothing listens on the backend, and use a dedicated closed TLS port.
	_ = s.svc.stop(t)
	closed := freeLoopbackPort(t)
	relay := fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", closed, s.relayID)
	res := runCLI(t, s.probeBin, "listen", "-key", s.keyA, "-peer", s.peerB, "-relay", relay, "-ca", s.ca1Path, "-timeout", "2s")
	assertFailureResult(t, "listen without relay", res, s.keyAraw)
	res = runCLI(t, s.probeBin, "dial", "-key", s.keyB, "-peer", s.peerA, "-relay", relay, "-ca", s.ca1Path, "-timeout", "2s")
	assertFailureResult(t, "dial without relay", res, s.keyBraw)
}

func TestProbeRejectsNonWhitelistedThirdIdentityAndUnreservedTarget(t *testing.T) {
	s := startProbeStack(t, []string{s.peerA, s.peerB})
	res := runCLI(t, s.probeBin, "listen", "-key", s.keyC, "-peer", s.peerB, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s")
	assertFailureResult(t, "non-whitelisted listen", res, s.keyAraw)
	waitRelayIdle(t, s.mgmtPort)
	m := serviceMetrics(t, s.mgmtPort)
	if m["cardmind_relay_reservations_total"] != 0 || m["cardmind_relay_reservations_rejected_total"] == 0 || m["cardmind_relay_forwarded_connections_total"] != 0 {
		t.Fatalf("non-whitelisted reservation metrics = %v", m)
	}

	listener := startProc(t, s.probeBin, nil, "listen", "-key", s.keyA, "-peer", s.peerB, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "3s")
	_, _ = waitReadyEvent(t, listener, 6*time.Second)
	res = runCLI(t, s.probeBin, "dial", "-key", s.keyC, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s")
	assertFailureResult(t, "non-whitelisted dial", res, s.keyAraw)
	mid := serviceMetrics(t, s.mgmtPort)
	if mid["cardmind_relay_forwarded_connections_total"] != 0 {
		t.Fatalf("non-whitelisted dial forwarded a circuit: %v", mid)
	}
	if code := listener.waitExit(t, 6*time.Second); code != 1 {
		t.Fatalf("listener exit after non-whitelisted dial attempt = %d, want 1", code)
	}
	requireNoSuccessJSON(t, listener.stdout.String())

	// An allowlisted but unreserved peer must also fail with no forwarding.
	weak := startProbeStack(t, []string{s.peerA, s.peerB, s.peerC})
	res = runCLI(t, weak.probeBin, "dial", "-key", weak.keyB, "-peer", weak.peerC, "-relay", weak.relay, "-ca", weak.ca1Path, "-timeout", "2s")
	assertFailureResult(t, "allowlisted unreserved target", res, weak.keyBraw)
	res = runCLI(t, weak.probeBin, "dial", "-key", weak.keyB, "-peer", weak.peerA, "-relay", weak.relay, "-ca", weak.ca1Path, "-timeout", "2s")
	assertFailureResult(t, "unreserved target", res, weak.keyBraw)
	wm := serviceMetrics(t, weak.mgmtPort)
	if wm["cardmind_relay_forwarded_connections_total"] != 0 || wm["cardmind_relay_reservations_total"] != 0 {
		t.Fatalf("unreserved target metrics = %v", wm)
	}
}

func TestProbeFailurePathsThroughRoguePeer(t *testing.T) {
	s := startProbeStack(t, []string{s.peerA, s.peerB})

	t.Run("dial divergent echo", func(t *testing.T) {
		guard := &rogueHostGuard{host: newRoguePeerHost(t, s.keyA), done: make(chan struct{})}
		t.Cleanup(guard.close)
		reserveRogueRelay(t, guard.host, s.wsPort, mustPeerID(t, s.relayID))
		guard.host.SetStreamHandler(testProbeProtocol, rogueListenerScript("divergent_echo", guard.done))
		res := runCLI(t, s.probeBin, "dial", "-key", s.keyB, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s", "-bytes", "256")
		assertFailureResult(t, "dial divergent echo", res, s.keyBraw)
		guard.close()
		waitRelayIdle(t, s.mgmtPort)
	})
	t.Run("dial truncated echo", func(t *testing.T) {
		guard := &rogueHostGuard{host: newRoguePeerHost(t, s.keyA), done: make(chan struct{})}
		t.Cleanup(guard.close)
		reserveRogueRelay(t, guard.host, s.wsPort, mustPeerID(t, s.relayID))
		guard.host.SetStreamHandler(testProbeProtocol, rogueListenerScript("truncated_echo", guard.done))
		res := runCLI(t, s.probeBin, "dial", "-key", s.keyB, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s", "-bytes", "256")
		assertFailureResult(t, "dial truncated echo", res, s.keyBraw)
		guard.close()
		waitRelayIdle(t, s.mgmtPort)
	})
	t.Run("dial wrong listen length", func(t *testing.T) {
		guard := &rogueHostGuard{host: newRoguePeerHost(t, s.keyA), done: make(chan struct{})}
		t.Cleanup(guard.close)
		reserveRogueRelay(t, guard.host, s.wsPort, mustPeerID(t, s.relayID))
		guard.host.SetStreamHandler(testProbeProtocol, rogueListenerScript("wrong_length", guard.done))
		res := runCLI(t, s.probeBin, "dial", "-key", s.keyB, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s", "-bytes", "256")
		assertFailureResult(t, "dial wrong length", res, s.keyBraw)
		guard.close()
		waitRelayIdle(t, s.mgmtPort)
	})
	t.Run("dial missing confirmation", func(t *testing.T) {
		guard := &rogueHostGuard{host: newRoguePeerHost(t, s.keyA), done: make(chan struct{})}
		t.Cleanup(guard.close)
		reserveRogueRelay(t, guard.host, s.wsPort, mustPeerID(t, s.relayID))
		guard.host.SetStreamHandler(testProbeProtocol, rogueListenerScript("no_confirmation", guard.done))
		res := runCLI(t, s.probeBin, "dial", "-key", s.keyB, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s", "-bytes", "256")
		assertFailureResult(t, "dial missing confirmation", res, s.keyBraw)
		guard.close()
		waitRelayIdle(t, s.mgmtPort)
	})
	t.Run("dial confirmation timeout", func(t *testing.T) {
		guard := &rogueHostGuard{host: newRoguePeerHost(t, s.keyA), done: make(chan struct{})}
		t.Cleanup(guard.close)
		reserveRogueRelay(t, guard.host, s.wsPort, mustPeerID(t, s.relayID))
		guard.host.SetStreamHandler(testProbeProtocol, rogueListenerScript("confirmation_timeout", guard.done))
		start := time.Now()
		res := runCLI(t, s.probeBin, "dial", "-key", s.keyB, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s", "-bytes", "256")
		assertFailureResult(t, "dial confirmation timeout", res, s.keyBraw)
		if time.Since(start) > 6*time.Second {
			t.Fatalf("dial confirmation timeout took too long: %s", time.Since(start))
		}
		guard.close()
		waitRelayIdle(t, s.mgmtPort)
	})

	listenerModes := []string{"divergent_echo", "truncated_verified", "missing_done", "done_timeout"}
	for _, mode := range listenerModes {
		t.Run("listen "+mode, func(t *testing.T) {
			waitRelayIdle(t, s.mgmtPort)
			listener := startProc(t, s.probeBin, nil, "listen", "-key", s.keyA, "-peer", s.peerB, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "3s")
			_, _ = waitReadyEvent(t, listener, 6*time.Second)
			guard := &rogueHostGuard{host: newRoguePeerHost(t, s.keyB), done: make(chan struct{})}
			t.Cleanup(guard.close)
			stream := rogueCircuitStream(t, guard.host, s.wsPort, mustPeerID(t, s.relayID), mustPeerID(t, s.peerA))
			go func() {
				rogueDialerScript(mode, guard.done)(stream)
				_ = stream.Close()
			}()
			code := listener.waitExit(t, 9*time.Second)
			if code != 1 {
				t.Fatalf("listener %s exit = %d, want 1; stdout=%q stderr=%q", mode, code, listener.stdout.String(), listener.stderr.String())
			}
			requireNoSuccessJSON(t, listener.stdout.String())
			assertNoKeyLeak(t, s.keyAraw, listener.stdout.String(), listener.stderr.String())
			guard.close()
			waitRelayIdle(t, s.mgmtPort)
		})
	}
}

func TestProbeCertificateAndParameterFailureDoNotConnect(t *testing.T) {
	s := startProbeStack(t, nil)
	if line := rawTLSExchange(t, s.proxy.frontPort, s.ca, "relay.example.com", "GET / HTTP/1.1\r\nHost: relay.example.com\r\nConnection: close\r\n\r\n"); !strings.HasPrefix(line, "HTTP/1.1 404 ") {
		t.Fatalf("non-WS request got %q", line)
	}
	res := runCLI(t, s.probeBin, "listen", "-key", s.keyA, "-peer", s.peerB, "-relay", s.relay, "-ca", s.ca2Path, "-timeout", "2s")
	assertFailureResult(t, "wrong CA listen", res, s.keyAraw)
	res = runCLI(t, s.probeBin, "dial", "-key", s.keyB, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca2Path, "-timeout", "2s")
	assertFailureResult(t, "wrong CA dial", res, s.keyBraw)
	_, dials, _, upgrades, _, _ := s.proxy.snapshot()
	if dials != 0 || upgrades != 0 {
		t.Fatalf("proxy dialed backend for TLS/parameter failures: dials=%d upgrades=%d", dials, upgrades)
	}
	m := serviceMetrics(t, s.mgmtPort)
	if m["cardmind_relay_reservations_total"] != 0 || m["cardmind_relay_forwarded_connections_total"] != 0 {
		t.Fatalf("service metrics changed for TLS/parameter failures: %v", m)
	}
	badArgs := [][]string{
		{"listen", "-key", s.keyA, "-peer", s.peerB, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "0s"},
		{"dial", "-key", s.keyB, "-peer", s.peerA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s", "-bytes", "1"},
		{"listen", "-key", s.keyA, "-relay", s.relay, "-ca", s.ca1Path, "-timeout", "2s"},
	}
	for _, args := range badArgs {
		res := runCLI(t, s.probeBin, args...)
		if res.code != 2 {
			t.Fatalf("bad args %v exit = %d, want 2; stderr=%q", args, res.code, res.stderr)
		}
	}
	_, dials, _, upgrades, _, _ = s.proxy.snapshot()
	if dials != 0 || upgrades != 0 {
		t.Fatalf("bad args connected: dials=%d upgrades=%d", dials, upgrades)
	}
	if code := s.svc.stop(t); code != 0 {
		t.Fatalf("service stop = %d", code)
	}
}

func mustPeerID(t *testing.T, text string) peer.ID {
	t.Helper()
	id, err := peer.Decode(text)
	if err != nil {
		t.Fatalf("decode peer %q: %v", text, err)
	}
	return id
}
