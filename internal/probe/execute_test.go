package probe

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/event"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
	relayv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
	ma "github.com/multiformats/go-multiaddr"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

type allowAllTestACL struct{}

func (allowAllTestACL) AllowReserve(peer.ID, ma.Multiaddr) bool          { return true }
func (allowAllTestACL) AllowConnect(peer.ID, ma.Multiaddr, peer.ID) bool { return true }

func loadTestIdentity(t *testing.T, name string) identity.Identity {
	t.Helper()
	path, _ := makeTestKey(t, name)
	id, err := identity.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func makeRelayCert(t *testing.T) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true, IsCA: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "relay.example.com"},
		DNSNames:  []string{"relay.example.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := tls.X509KeyPair(
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER}),
	)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return cert, pool
}

type inProcessRelay struct {
	relay RelayAddr
	pool  *x509.CertPool
	host  host.Host
	svc   *relayv2.Relay
	once  sync.Once
}

func startInProcessRelay(t *testing.T) *inProcessRelay {
	t.Helper()
	relayID := loadTestIdentity(t, "relay.key")
	cert, pool := makeRelayCert(t)
	announce := ma.StringCast("/dns/relay.example.com/tcp/443/tls/ws")
	h, err := libp2p.New(
		libp2p.Identity(relayID.Key),
		libp2p.ListenAddrStrings("/ip4/127.0.0.1/tcp/0/tls/ws"),
		libp2p.AddrsFactory(func([]ma.Multiaddr) []ma.Multiaddr { return []ma.Multiaddr{announce} }),
		libp2p.Transport(ws.New, ws.WithTLSConfig(&tls.Config{Certificates: []tls.Certificate{cert}})),
		libp2p.Security(noise.ID, noise.New),
		libp2p.DisableRelay(),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
	if err != nil {
		t.Fatalf("start in-process relay host: %v", err)
	}
	port := ""
	for _, addr := range h.Network().ListenAddresses() {
		if value, err := addr.ValueForProtocol(ma.P_TCP); err == nil {
			port = value
			break
		}
	}
	if port == "" {
		_ = h.Close()
		t.Fatal("in-process relay has no tcp listen port")
	}
	relay, err := ParseRelayAddr("/ip4/127.0.0.1/tcp/" + port + "/tls/sni/relay.example.com/ws/p2p/" + relayID.ID.String())
	if err != nil {
		_ = h.Close()
		t.Fatalf("parse in-process relay addr: %v", err)
	}
	svc, err := relayv2.New(h, relayv2.WithACL(allowAllTestACL{}))
	if err != nil {
		_ = h.Close()
		t.Fatalf("start in-process relay service: %v", err)
	}
	r := &inProcessRelay{relay: relay, pool: pool, host: h, svc: svc}
	t.Cleanup(r.close)
	return r
}

func (r *inProcessRelay) close() {
	r.once.Do(func() {
		if r.svc != nil {
			_ = r.svc.Close()
		}
		_ = r.host.Close()
	})
}

func waitContains(t *testing.T, buf *syncBuffer, needle string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), needle) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %q in %q", needle, buf.String())
}

func TestExecuteInProcessRelaySuccessAndFailures(t *testing.T) {
	idA := loadTestIdentity(t, "a.key")
	idB := loadTestIdentity(t, "b.key")

	t.Run("listen and dial succeed", func(t *testing.T) {
		r := startInProcessRelay(t)
		listenOut, listenErr := &syncBuffer{}, &syncBuffer{}
		dialOut, dialErr := &syncBuffer{}, &syncBuffer{}
		listenCfg := EndpointConfig{Role: "listen", ID: idA, Relay: r.relay, PeerID: idB.ID, Timeout: 5 * time.Second, CAPool: r.pool}
		dialCfg := EndpointConfig{Role: "dial", ID: idB, Relay: r.relay, PeerID: idA.ID, Timeout: 5 * time.Second, Bytes: 128, CAPool: r.pool}
		listenResult := make(chan int, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			listenResult <- Execute(ctx, listenCfg, listenOut, listenErr)
		}()
		waitContains(t, listenOut, `"event":"ready"`, 3*time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if code := Execute(ctx, dialCfg, dialOut, dialErr); code != 0 {
			t.Fatalf("dial Execute = %d stderr=%q", code, dialErr.String())
		}
		select {
		case code := <-listenResult:
			if code != 0 {
				t.Fatalf("listen Execute = %d stderr=%q", code, listenErr.String())
			}
		case <-time.After(3 * time.Second):
			t.Fatal("listener did not finish")
		}
		for label, out := range map[string]string{"listen": listenOut.String(), "dial": dialOut.String()} {
			if !strings.Contains(out, `"path":"/p2p-circuit"`) || !strings.Contains(out, `"limited":true`) || !strings.Contains(out, `"verified":true`) {
				t.Fatalf("%s output missing proof: %q", label, out)
			}
		}
		if !strings.Contains(listenErr.String(), "p2p-circuit") || !strings.Contains(dialErr.String(), "limited=true") {
			t.Fatalf("stderr summary missing: listen=%q dial=%q", listenErr.String(), dialErr.String())
		}
	})

	t.Run("dial without reservation fails", func(t *testing.T) {
		r := startInProcessRelay(t)
		out, errBuf := &syncBuffer{}, &syncBuffer{}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cfg := EndpointConfig{Role: "dial", ID: idB, Relay: r.relay, PeerID: idA.ID, Timeout: 2 * time.Second, Bytes: 128, CAPool: r.pool}
		if code := Execute(ctx, cfg, out, errBuf); code != 1 {
			t.Fatalf("dial without reservation = %d stderr=%q", code, errBuf.String())
		}
		if out.String() != "" || errBuf.String() == "" {
			t.Fatalf("unexpected output stdout=%q stderr=%q", out.String(), errBuf.String())
		}
	})

	t.Run("listen times out without dialer", func(t *testing.T) {
		r := startInProcessRelay(t)
		out, errBuf := &syncBuffer{}, &syncBuffer{}
		ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
		defer cancel()
		cfg := EndpointConfig{Role: "listen", ID: idA, Relay: r.relay, PeerID: idB.ID, Timeout: 250 * time.Millisecond, CAPool: r.pool}
		if code := Execute(ctx, cfg, out, errBuf); code != 1 {
			t.Fatalf("timeout listen = %d", code)
		}
		if !strings.Contains(out.String(), `"event":"ready"`) || !strings.Contains(errBuf.String(), "timed out waiting for dial") {
			t.Fatalf("timeout output stdout=%q stderr=%q", out.String(), errBuf.String())
		}
	})

	t.Run("listen detects relay disconnect", func(t *testing.T) {
		r := startInProcessRelay(t)
		out, errBuf := &syncBuffer{}, &syncBuffer{}
		cfg := EndpointConfig{Role: "listen", ID: idA, Relay: r.relay, PeerID: idB.ID, Timeout: 3 * time.Second, CAPool: r.pool}
		codeCh := make(chan int, 1)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			codeCh <- Execute(ctx, cfg, out, errBuf)
		}()
		waitContains(t, out, `"event":"ready"`, 3*time.Second)
		r.close()
		select {
		case code := <-codeCh:
			if code != 1 || !strings.Contains(errBuf.String(), "relay disconnected") {
				t.Fatalf("disconnect listen code=%d stderr=%q", code, errBuf.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("listener did not detect relay disconnect")
		}
	})

	t.Run("start host failure", func(t *testing.T) {
		r := startInProcessRelay(t)
		out, errBuf := &syncBuffer{}, &syncBuffer{}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		cfg := EndpointConfig{Role: "listen", Relay: r.relay, PeerID: idB.ID, Timeout: time.Second, CAPool: r.pool}
		if code := Execute(ctx, cfg, out, errBuf); code != 1 || !strings.Contains(errBuf.String(), "start host") {
			t.Fatalf("start host failure code=%d stderr=%q", code, errBuf.String())
		}
	})

	t.Run("connect relay failure", func(t *testing.T) {
		r := startInProcessRelay(t)
		closed := freeTCPPort(t)
		badRelay, err := ParseRelayAddr(fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/tls/sni/relay.example.com/ws/p2p/%s", closed, r.relay.RelayID.String()))
		if err != nil {
			t.Fatal(err)
		}
		out, errBuf := &syncBuffer{}, &syncBuffer{}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		cfg := EndpointConfig{Role: "listen", ID: idA, Relay: badRelay, PeerID: idB.ID, Timeout: time.Second, CAPool: r.pool}
		if code := Execute(ctx, cfg, out, errBuf); code != 1 || !strings.Contains(errBuf.String(), "connect relay") {
			t.Fatalf("connect failure code=%d stderr=%q", code, errBuf.String())
		}
	})
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

func TestWaitListenerStream(t *testing.T) {
	streams := make(chan network.Stream, 1)
	var fake network.Stream = nil
	streams <- fake
	got, err := waitListenerStream(context.Background(), streams, make(chan struct{}))
	if err != nil || got != nil {
		t.Fatalf("stream case got=%v err=%v", got, err)
	}
	lost := make(chan struct{})
	close(lost)
	if _, err := waitListenerStream(context.Background(), make(chan network.Stream), lost); err == nil || !strings.Contains(err.Error(), "relay disconnected") {
		t.Fatalf("relay lost err = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := waitListenerStream(ctx, make(chan network.Stream), make(chan struct{})); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("timeout err = %v", err)
	}
}

func TestWriteJSONLineDoesNotEscapeHTML(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteJSONLine(&buf, map[string]string{"x": "<tag>&"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "<tag>&") || strings.Contains(buf.String(), "\\u003c") {
		t.Fatalf("WriteJSONLine escaped HTML: %q", buf.String())
	}
	if err := WriteJSONLine(failingWriter{}, map[string]string{"x": "y"}); err == nil {
		t.Fatal("WriteJSONLine accepted failing writer")
	}
}

func TestRunListenEndpointErrorBranches(t *testing.T) {
	idA := loadTestIdentity(t, "a.key")
	idB := loadTestIdentity(t, "b.key")
	f := newVoucherFixture(t)
	f.now = time.Now()
	f.localID = idA.ID
	rsvp, _ := f.validReservation(t)
	status := pbv2.Status_OK
	duration := uint32(300)
	data := uint64(1 << 20)
	resp := &pbv2.HopMessage{Type: pbv2.HopMessage_STATUS.Enum(), Status: &status, Reservation: rsvp, Limit: &pbv2.Limit{Duration: &duration, Data: &data}}
	respBytes := encodeHopResponse(t, resp)
	cfg := EndpointConfig{Role: "listen", ID: idA, Relay: f.relayAddr, PeerID: idB.ID, Timeout: time.Second}

	t.Run("subscribe failure", func(t *testing.T) {
		h := &fakeRunHost{bus: fakeBus{err: errors.New("bus down")}}
		var out, errBuf bytes.Buffer
		code := runListenEndpoint(context.Background(), &out, &errBuf, h, cfg)
		if code != 1 || !strings.Contains(errBuf.String(), "subscribe relay events") {
			t.Fatalf("subscribe failure code=%d stderr=%q", code, errBuf.String())
		}
	})
	t.Run("reserve stream failure", func(t *testing.T) {
		sub := &fakeSubscription{out: make(chan any, 1)}
		h := &fakeRunHost{bus: fakeBus{sub: sub}, newStreamErr: errors.New("no stream")}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var out, errBuf bytes.Buffer
		code := runListenEndpoint(ctx, &out, &errBuf, h, cfg)
		if code != 1 || !strings.Contains(errBuf.String(), "listen: reserve:") {
			t.Fatalf("reserve failure code=%d stderr=%q", code, errBuf.String())
		}
	})
	t.Run("write ready failure", func(t *testing.T) {
		sub := &fakeSubscription{out: make(chan any, 1)}
		reserveStream := &fakeSessionStream{reader: bytes.NewReader(respBytes), writer: &bytes.Buffer{}}
		h := &fakeRunHost{bus: fakeBus{sub: sub}, reserveStream: reserveStream}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var errBuf bytes.Buffer
		code := runListenEndpoint(ctx, failingWriter{}, &errBuf, h, cfg)
		if code != 1 || !strings.Contains(errBuf.String(), "listen: write ready:") {
			t.Fatalf("write ready failure code=%d stderr=%q", code, errBuf.String())
		}
	})
	t.Run("exchange failure", func(t *testing.T) {
		sub := &fakeSubscription{out: make(chan any, 1)}
		reserveStream := &fakeSessionStream{reader: bytes.NewReader(respBytes), writer: &bytes.Buffer{}}
		h := &fakeRunHost{bus: fakeBus{sub: sub}, reserveStream: reserveStream}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		var out, errBuf syncBuffer
		done := make(chan int, 1)
		go func() {
			done <- runListenEndpoint(ctx, &out, &errBuf, h, cfg)
		}()
		waitContains(t, &out, `"event":"ready"`, time.Second)
		badStream := &fakeSessionStream{netConn: fakeBadConn{}}
		h.mu.Lock()
		handler := h.handler
		h.mu.Unlock()
		if handler == nil {
			t.Fatal("listener did not register stream handler")
		}
		handler(badStream)
		select {
		case code := <-done:
			if code != 1 || !strings.Contains(errBuf.String(), "listen: exchange:") || !badStream.reset {
				t.Fatalf("exchange failure code=%d stderr=%q reset=%v", code, errBuf.String(), badStream.reset)
			}
		case <-time.After(time.Second):
			t.Fatal("listener did not exit after exchange failure")
		}
	})
}

type fakeRunHost struct {
	host.Host
	bus           event.Bus
	mu            sync.Mutex
	handler       network.StreamHandler
	newStreamErr  error
	reserveStream network.Stream
}

func (h *fakeRunHost) SetStreamHandler(_ protocol.ID, handler network.StreamHandler) {
	h.mu.Lock()
	h.handler = handler
	h.mu.Unlock()
}

func (h *fakeRunHost) EventBus() event.Bus { return h.bus }

func (h *fakeRunHost) NewStream(context.Context, peer.ID, ...protocol.ID) (network.Stream, error) {
	if h.newStreamErr != nil {
		return nil, h.newStreamErr
	}
	return h.reserveStream, nil
}

type fakeBadConn struct {
	network.Conn
}

func (fakeBadConn) ConnState() network.ConnectionState { return network.ConnectionState{} }
func (fakeBadConn) RemotePeer() peer.ID                { return "" }
func (fakeBadConn) Stat() network.ConnStats {
	var st network.ConnStats
	st.Limited = true
	return st
}
func (fakeBadConn) RemoteMultiaddr() ma.Multiaddr { return ma.StringCast("/p2p-circuit") }

func TestResultEventSerializesRawConnStateFields(t *testing.T) {
	t.Run("round trip preserves raw conn state", func(t *testing.T) {
		input := `{"event":"result","role":"listen","peer":"p","remote_peer":"r","relay":"l","path":"/p2p-circuit","limited":true,"transport":"p2p-circuit","security":"/noise","connstate_transport":"tcp","connstate_security":"/noise","listen_addrs":[],"sent_bytes":1,"received_bytes":2,"echoed_bytes":2,"verified":true}`
		var evt ResultEvent
		if err := json.Unmarshal([]byte(input), &evt); err != nil {
			t.Fatalf("unmarshal ResultEvent: %v", err)
		}
		var out bytes.Buffer
		if err := WriteJSONLine(&out, evt); err != nil {
			t.Fatalf("WriteJSONLine: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("decode emitted result: %v", err)
		}
		if decoded["connstate_transport"] != "tcp" || decoded["connstate_security"] != "/noise" {
			t.Fatalf("raw conn state not serialized: %s", out.String())
		}
		if decoded["transport"] != "p2p-circuit" || decoded["security"] != "/noise" {
			t.Fatalf("logical transport/security changed: %s", out.String())
		}
	})
	t.Run("emitResult includes raw conn state keys", func(t *testing.T) {
		id := loadTestIdentity(t, "raw-writer.key")
		relayID := loadTestIdentity(t, "raw-writer-relay.key")
		relay, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		cfg := EndpointConfig{Role: "dial", ID: id, Relay: relay, PeerID: relayID.ID}
		outcome := Outcome{Path: "/p2p-circuit", Limited: true, Transport: "p2p-circuit", Security: "/noise", ListenAddrs: []string{}, SentBytes: 1, ReceivedBytes: 2, EchoedBytes: 3, Verified: true}
		var out, errBuf bytes.Buffer
		if code := emitResult(&out, &errBuf, cfg, outcome); code != 0 {
			t.Fatalf("emitResult code = %d stderr=%q", code, errBuf.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatalf("decode emitResult: %v", err)
		}
		for _, key := range []string{"connstate_transport", "connstate_security"} {
			if _, ok := decoded[key].(string); !ok {
				t.Fatalf("emitResult missing string field %s: %s", key, out.String())
			}
		}
	})
}

func TestResultWritersAndWriteErrors(t *testing.T) {
	id := loadTestIdentity(t, "writer.key")
	relayID := loadTestIdentity(t, "writer-relay.key")
	relay, err := ParseRelayAddr("/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	cfg := EndpointConfig{Role: "dial", ID: id, Relay: relay, PeerID: relayID.ID}
	info := ReservationInfo{LimitData: 123, LimitDuration: time.Second, AnnounceAddrs: []string{"/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID.ID.String()}}
	var okOut, okErr bytes.Buffer
	if err := writeReadyEvent(&okOut, cfg, info); err != nil || !strings.Contains(okOut.String(), `"voucher_verified":true`) {
		t.Fatalf("writeReadyEvent = %v out=%q", err, okOut.String())
	}
	if err := writeReadyEvent(failingWriter{}, cfg, info); err == nil {
		t.Fatal("writeReadyEvent accepted failing writer")
	}
	outcome := Outcome{Path: "/p2p-circuit", Limited: true, Transport: "p2p-circuit", Security: "/noise", ListenAddrs: []string{}, SentBytes: 1, ReceivedBytes: 2, EchoedBytes: 3, Verified: true}
	if code := emitResult(&okOut, &okErr, cfg, outcome); code != 0 {
		t.Fatalf("emitResult code = %d", code)
	}
	if !strings.Contains(okOut.String(), `"sent_bytes":1`) || !strings.Contains(okErr.String(), "limited=true") {
		t.Fatalf("emitResult output out=%q err=%q", okOut.String(), okErr.String())
	}
	var failErr bytes.Buffer
	if code := emitResult(failingWriter{}, &failErr, cfg, outcome); code != 1 || !strings.Contains(failErr.String(), "write result") {
		t.Fatalf("emitResult failing writer code=%d err=%q", code, failErr.String())
	}
}
