package probe_test

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type wssProxy struct {
	frontPort     int
	backendPort   int
	expectedSNI   string
	mu            sync.Mutex
	snis          []string
	backendDials  int
	rejected      int
	upgrades      int
	forwardPaths  []string
	backendPaths  []string
	listener      net.Listener
	upstreamTries int
}

func startWSSProxy(t *testing.T, cert tls.Certificate, backendPort int, expectedSNI string) *wssProxy {
	t.Helper()
	rawLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &wssProxy{
		frontPort:   rawLn.Addr().(*net.TCPAddr).Port,
		backendPort: backendPort,
		expectedSNI: expectedSNI,
		listener:    rawLn,
	}
	tlsConfig := &tls.Config{
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			p.mu.Lock()
			p.snis = append(p.snis, hello.ServerName)
			p.mu.Unlock()
			return &cert, nil
		},
	}
	t.Cleanup(func() { _ = rawLn.Close() })
	go func() {
		for {
			conn, err := rawLn.Accept()
			if err != nil {
				return
			}
			go p.handle(conn, tlsConfig)
		}
	}()
	return p
}

func (p *wssProxy) snapshot() (snis []string, backendDials, rejected, upgrades int, forwardPaths, backendPaths []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.snis...), p.backendDials, p.rejected, p.upgrades, append([]string(nil), p.forwardPaths...), append([]string(nil), p.backendPaths...)
}

func (p *wssProxy) handle(raw net.Conn, cfg *tls.Config) {
	defer raw.Close()
	tlsConn := tls.Server(raw, cfg)
	_ = tlsConn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := tlsConn.Handshake(); err != nil {
		return
	}
	reader := bufio.NewReader(tlsConn)
	var lines []string
	headerBytes := 0
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		headerBytes += len(line)
		if headerBytes > 16384 {
			return
		}
		if line == "\r\n" {
			break
		}
		lines = append(lines, strings.TrimSuffix(line, "\r\n"))
	}
	if len(lines) == 0 || lines[0] != "GET / HTTP/1.1" {
		p.reject(tlsConn)
		return
	}
	headers := map[string]string{}
	var rawHeaders []string
	for _, line := range lines[1:] {
		idx := strings.Index(line, ":")
		if idx <= 0 {
			p.reject(tlsConn)
			return
		}
		name := strings.TrimSpace(line[:idx])
		value := strings.TrimSpace(line[idx+1:])
		key := strings.ToLower(name)
		if prev, ok := headers[key]; ok {
			headers[key] = prev + ", " + value
		} else {
			headers[key] = value
		}
		rawHeaders = append(rawHeaders, name+": "+value)
	}
	if headers["host"] == "" || !strings.EqualFold(headers["upgrade"], "websocket") || !hasToken(headers["connection"], "upgrade") {
		p.reject(tlsConn)
		return
	}
	backend, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", p.backendPort), 3*time.Second)
	if err != nil {
		p.mu.Lock()
		p.backendDials++
		p.mu.Unlock()
		_, _ = tlsConn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
		return
	}
	p.mu.Lock()
	p.backendDials++
	p.forwardPaths = append(p.forwardPaths, "/")
	p.backendPaths = append(p.backendPaths, "/")
	p.mu.Unlock()
	defer backend.Close()
	req := "GET / HTTP/1.1\r\n" + strings.Join(rawHeaders, "\r\n") + "\r\n\r\n"
	if _, err := backend.Write([]byte(req)); err != nil {
		return
	}
	backendReader := bufio.NewReader(backend)
	var respLines []string
	for {
		line, err := backendReader.ReadString('\n')
		if err != nil {
			return
		}
		respLines = append(respLines, line)
		if line == "\r\n" {
			break
		}
	}
	if len(respLines) == 0 || !strings.HasPrefix(respLines[0], "HTTP/1.1 101") {
		_, _ = tlsConn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
		return
	}
	p.mu.Lock()
	p.upgrades++
	p.mu.Unlock()
	if _, err := tlsConn.Write([]byte(strings.Join(respLines, ""))); err != nil {
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})
	_ = backend.SetDeadline(time.Time{})
	if n := backendReader.Buffered(); n > 0 {
		buf, _ := backendReader.Peek(n)
		if _, err := tlsConn.Write(buf); err != nil {
			return
		}
		_, _ = backendReader.Discard(n)
	}
	if n := reader.Buffered(); n > 0 {
		buf, _ := reader.Peek(n)
		if _, err := backend.Write(buf); err != nil {
			return
		}
		_, _ = reader.Discard(n)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(backend, tlsConn)
		if tc, ok := backend.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(tlsConn, backend)
		_ = tlsConn.CloseWrite()
	}()
	wg.Wait()
}

func (p *wssProxy) reject(conn net.Conn) {
	p.mu.Lock()
	p.rejected++
	p.mu.Unlock()
	_, _ = conn.Write([]byte("HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
}

func hasToken(value, want string) bool {
	for _, part := range strings.Split(value, ",") {
		if strings.EqualFold(strings.TrimSpace(part), want) {
			return true
		}
	}
	return false
}

func rawTLSExchange(t *testing.T, port int, ca *testCA, sni, request string) string {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(ca.certPEM)
	conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port), &tls.Config{RootCAs: pool, ServerName: sni})
	if err != nil {
		t.Fatalf("tls dial: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte(request)); err != nil {
		t.Fatalf("write request: %v", err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return line
}

func TestWSSProxyListenReservationReadyAndTimeout(t *testing.T) {
	probeBin := probeBinary(t)
	svcBin := serviceBinary(t)
	dir := newPrivateDir(t)
	svcKey, relayID, _ := keygenIdentity(t, probeBin, dir, "svc")
	keyA, peerA, keyDataA := keygenIdentity(t, probeBin, dir, "a")
	keyB, peerB, _ := keygenIdentity(t, probeBin, dir, "b")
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

	negativeRequests := []string{
		"GET / HTTP/1.1\r\nHost: relay.example.com\r\nConnection: close\r\n\r\n",
		"GET /relay HTTP/1.1\r\nHost: relay.example.com\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGVzdA==\r\nSec-WebSocket-Version: 13\r\n\r\n",
		"GET /metrics HTTP/1.1\r\nHost: relay.example.com\r\nConnection: close\r\n\r\n",
		"GET /healthz HTTP/1.1\r\nHost: relay.example.com\r\nConnection: close\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: relay.example.com\r\nUpgrade: h2c\r\nConnection: Upgrade\r\n\r\n",
		"GET / HTTP/1.1\r\nHost: relay.example.com\r\nUpgrade: websocket\r\nConnection: close\r\n\r\n",
		"GET / HTTP/1.1\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: dGVzdA==\r\nSec-WebSocket-Version: 13\r\n\r\n",
	}
	for _, req := range negativeRequests {
		line := rawTLSExchange(t, proxy.frontPort, ca, "relay.example.com", req)
		if !strings.HasPrefix(line, "HTTP/1.1 404 ") {
			t.Fatalf("negative request %q got %q, want 404", req, line)
		}
	}
	if snis, dials, rejected, upgrades, fwd, backendPaths := proxy.snapshot(); dials != 0 || upgrades != 0 || len(fwd) != 0 || len(backendPaths) != 0 || rejected < len(negativeRequests) {
		t.Fatalf("proxy forwarded rejected requests: snis=%v dials=%d rejected=%d upgrades=%d fwd=%v backend=%v", snis, dials, rejected, upgrades, fwd, backendPaths)
	}

	relayAddr := fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", proxy.frontPort, relayID)
	listener := startProc(t, probeBin, nil, "listen", "-key", keyA, "-peer", peerB, "-relay", relayAddr, "-ca", ca.path, "-timeout", "2s")
	readyJSON, readyRaw := waitReadyEvent(t, listener, 6*time.Second)
	if readyJSON["event"] != "ready" || readyJSON["role"] != "listen" {
		t.Fatalf("unexpected ready event: %s", readyRaw)
	}
	if readyJSON["peer"] != peerA || readyJSON["relay"] != relayID {
		t.Fatalf("ready peer/relay mismatch: %s", readyRaw)
	}
	if readyJSON["voucher_verified"] != true {
		t.Fatalf("ready did not report voucher verification: %s", readyRaw)
	}
	if limitBytes, _ := readyJSON["limit_bytes"].(float64); limitBytes <= 0 {
		t.Fatalf("ready limit_bytes invalid: %s", readyRaw)
	}
	if limitDur, _ := readyJSON["limit_duration_seconds"].(float64); limitDur <= 0 {
		t.Fatalf("ready limit_duration_seconds invalid: %s", readyRaw)
	}
	announce, _ := readyJSON["announce_addrs"].([]any)
	wantAnnounce := "/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID
	if len(announce) != 1 || announce[0] != wantAnnounce {
		t.Fatalf("announce_addrs = %v, want [%s]; raw=%s", announce, wantAnnounce, readyRaw)
	}
	for _, needle := range []string{"127.0.0.1", "/ip4/", "/ip6/", "localhost", "voucher\":"} {
		if strings.Contains(readyRaw, needle) {
			t.Fatalf("ready event contains forbidden %q: %s", needle, readyRaw)
		}
	}
	assertNoKeyLeak(t, keyDataA, readyRaw)

	mid := serviceMetrics(t, mgmtPort)
	if mid["cardmind_relay_reservations_total"] != 1 || mid["cardmind_relay_reservations_active"] != 1 {
		t.Fatalf("reservation metrics = %v, want total=1 active=1", mid)
	}
	if mid["cardmind_relay_forwarded_connections_total"] != 0 || mid["cardmind_relay_forwarded_bytes_total"] != 0 {
		t.Fatalf("forward metrics before dial = %v, want 0", mid)
	}
	snis, dials, _, upgrades, fwd, backendPaths := proxy.snapshot()
	if dials < 1 || upgrades < 1 || len(fwd) == 0 {
		t.Fatalf("proxy did not observe WS upgrade: snis=%v dials=%d upgrades=%d fwd=%v backend=%v", snis, dials, upgrades, fwd, backendPaths)
	}
	for _, s := range snis {
		if s != "relay.example.com" {
			t.Fatalf("unexpected SNI %q, want relay.example.com; all=%v", s, snis)
		}
	}
	for _, p := range fwd {
		if p != "/" {
			t.Fatalf("proxy forwarded path %q, want only /", p)
		}
	}
	for _, p := range backendPaths {
		if p != "/" {
			t.Fatalf("backend path %q, want only /", p)
		}
	}

	code := listener.waitExit(t, 7*time.Second)
	if code != 1 {
		t.Fatalf("listener timeout exit = %d, want 1; stdout=%q stderr=%q", code, listener.stdout.String(), listener.stderr.String())
	}
	if strings.Contains(listener.stdout.String(), `"limited":true`) {
		t.Fatalf("timed out listener emitted success JSON: %q", listener.stdout.String())
	}
	if listener.stderr.String() == "" {
		t.Fatal("timed out listener wrote no stderr")
	}
	assertNoKeyLeak(t, keyDataA, listener.stdout.String(), listener.stderr.String())

	deadline := time.Now().Add(2 * time.Second)
	for {
		after := serviceMetrics(t, mgmtPort)
		if after["cardmind_relay_reservations_active"] == 0 {
			if after["cardmind_relay_forwarded_connections_total"] != 0 {
				t.Fatalf("timeout listener forwarded connections: %v", after)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reservation did not release after listener timeout: %v", after)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if code := svc.stop(t); code != 0 {
		t.Fatalf("service stop = %d stderr=%q", code, svc.stderr.String())
	}
}

func waitReadyEvent(t *testing.T, p *proc, timeout time.Duration) (map[string]any, string) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case line := <-p.lines:
			var obj map[string]any
			if err := json.Unmarshal([]byte(line), &obj); err == nil && obj["event"] == "ready" {
				return obj, line
			}
		case <-timer.C:
			t.Fatalf("timeout waiting for ready event; stdout=%q stderr=%q", p.stdout.String(), p.stderr.String())
		}
	}
}

var _ = os.Getenv
