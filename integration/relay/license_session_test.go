package relay_test

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/session"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/peerstore"
	circuitv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/client"
	pbv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/pb"
)

type fakeLicensing struct {
	mu     sync.Mutex
	status int
	calls  int
}

func (f *fakeLicensing) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls++
	status := f.status
	f.mu.Unlock()
	if r.Method != http.MethodPost || r.URL.Path != "/projects/cardmind/verify_license" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Header.Get("Authorization") != "Bearer verify-e2e-secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var body struct {
		License  string `json:"license"`
		DeviceID string `json:"device_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<10)).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if status != 0 {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch body.License {
	case "license-A", "license-B":
		_, _ = w.Write([]byte(`{"valid":true}`))
	case "revoked", "expired", "not_found", "device_limit":
		_, _ = w.Write([]byte(`{"valid":false,"reason":"` + body.License + `"}`))
	default:
		_, _ = w.Write([]byte(`{"valid":false,"reason":"invalid"}`))
	}
}

func (f *fakeLicensing) setStatus(status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status = status
}

func (f *fakeLicensing) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type sessionReply struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	Error     string `json:"error"`
	Reason    string `json:"reason"`
}

func postSession(t *testing.T, baseURL, body string) (int, sessionReply) {
	t.Helper()
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Post(baseURL+"/session", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST /session: %v", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<10))
	if err != nil {
		t.Fatalf("read /session: %v", err)
	}
	var reply sessionReply
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatalf("decode /session %q: %v", raw, err)
		}
	}
	return resp.StatusCode, reply
}

func sessionBody(license, deviceID string) string {
	return fmt.Sprintf(`{"license":%q,"device_id":%q}`, license, deviceID)
}

func authenticateHost(t *testing.T, h host.Host, relayInfo peer.AddrInfo, token string) authReply {
	t.Helper()
	return sendAuthLine(t, h, relayInfo, fmt.Sprintf("{\"token\":%q}\n", token))
}

func sendAuthLine(t *testing.T, h host.Host, relayInfo peer.AddrInfo, line string) authReply {
	t.Helper()
	ctx, cancel := ctxWithTimeout(t, 8*time.Second)
	defer cancel()
	h.Peerstore().AddAddrs(relayInfo.ID, relayInfo.Addrs, peerstore.TempAddrTTL)
	if err := h.Connect(ctx, relayInfo); err != nil {
		t.Fatalf("connect relay: %v", err)
	}
	stream, err := h.NewStream(ctx, relayInfo.ID, session.AuthProtocolID)
	if err != nil {
		t.Fatalf("open auth stream: %v", err)
	}
	defer stream.Close()
	if _, err := io.WriteString(stream, line); err != nil {
		t.Fatalf("write auth line: %v", err)
	}
	responseLine, err := bufio.NewReader(stream).ReadString('\n')
	if err != nil {
		t.Fatalf("read auth reply: %v", err)
	}
	var reply authReply
	if err := json.Unmarshal([]byte(strings.TrimSpace(responseLine)), &reply); err != nil {
		t.Fatalf("decode auth reply %q: %v", responseLine, err)
	}
	return reply
}

type authReply struct {
	OK     bool   `json:"ok"`
	Reason string `json:"reason"`
}

func reserveHost(t *testing.T, h host.Host, relayInfo peer.AddrInfo) error {
	t.Helper()
	ctx, cancel := ctxWithTimeout(t, 8*time.Second)
	defer cancel()
	_, err := circuitv2.Reserve(ctx, h, relayInfo)
	return err
}

func assertReserveDenied(t *testing.T, h host.Host, relayInfo peer.AddrInfo) {
	t.Helper()
	err := reserveHost(t, h, relayInfo)
	var rerr circuitv2.ReservationError
	if !errors.As(err, &rerr) || rerr.Status != pbv2.Status_PERMISSION_DENIED {
		t.Fatalf("reserve error = %v, want PERMISSION_DENIED", err)
	}
}

func rawAuthToken(key []byte, header, claims string) string {
	headerPart := base64.RawURLEncoding.EncodeToString([]byte(header))
	claimsPart := base64.RawURLEncoding.EncodeToString([]byte(claims))
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(headerPart + "." + claimsPart))
	return headerPart + "." + claimsPart + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestLicenseSessionEndToEnd(t *testing.T) {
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
	hostC := newWSTestHost(t)
	staticPeer := validPeerString(t)
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfig(t, dir, wsPort, mgmtPort, keyPath, []string{staticPeer})

	fake := &fakeLicensing{}
	licensing := httptest.NewServer(fake)
	defer licensing.Close()
	signingKey := strings.Repeat("k", 32)
	verifyKey := "verify-e2e-secret"
	proc := startServeWithEnv(t, bin, cfgPath, map[string]string{
		"RELAY_LICENSE_URL":         licensing.URL,
		"RELAY_LICENSE_VERIFY_KEY":  verifyKey,
		"RELAY_SESSION_SIGNING_KEY": signingKey,
		"RELAY_PROJECT_ID":          "cardmind",
	})
	waitHealthz(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort), 10*time.Second)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", mgmtPort)
	relayInfo := relayAddrInfo(t, wsPort, relayID)

	for _, reason := range []string{"revoked", "expired", "not_found"} {
		status, reply := postSession(t, baseURL, sessionBody(reason, hostA.ID().String()))
		if status != http.StatusUnauthorized || reply.Error != "invalid_license" || reply.Reason != reason {
			t.Fatalf("%s status=%d reply=%+v", reason, status, reply)
		}
	}
	callsBeforeBadRequests := fake.callCount()
	badRequests := []string{
		`{}`,
		sessionBody("", hostA.ID().String()),
		sessionBody("license-A", "not-a-peer"),
		`{"license":"license-A","device_id":"` + hostA.ID().String() + `","extra":true}`,
		`{"license":"` + strings.Repeat("x", 20<<10) + `","device_id":"` + hostA.ID().String() + `"}`,
	}
	for _, body := range badRequests {
		status, reply := postSession(t, baseURL, body)
		if status != http.StatusBadRequest || reply.Error != "invalid_request" {
			t.Fatalf("bad request %.60q status=%d reply=%+v", body, status, reply)
		}
	}
	if got := fake.callCount(); got != callsBeforeBadRequests {
		t.Fatalf("licensing calls after bad requests = %d, want %d", got, callsBeforeBadRequests)
	}

	status, first := postSession(t, baseURL, sessionBody("license-A", hostA.ID().String()))
	if status != http.StatusOK || first.Token == "" {
		t.Fatalf("first session status=%d reply=%+v", status, first)
	}
	status, renewed := postSession(t, baseURL, sessionBody("license-A", hostA.ID().String()))
	if status != http.StatusOK || renewed.Token == "" {
		t.Fatalf("renewed session status=%d reply=%+v", status, renewed)
	}
	if first.Token == renewed.Token {
		t.Fatal("renewal returned the same token")
	}
	status, second := postSession(t, baseURL, sessionBody("license-B", hostB.ID().String()))
	if status != http.StatusOK || second.Token == "" {
		t.Fatalf("second session status=%d reply=%+v", status, second)
	}

	signer, err := session.NewSigner([]byte(signingKey))
	if err != nil {
		t.Fatal(err)
	}
	claims, err := signer.Verify(first.Token)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	if claims.Subject != "license-A" || claims.DeviceID != hostA.ID().String() || claims.ExpiresAt != first.ExpiresAt {
		t.Fatalf("claims=%+v expires_at=%d", claims, first.ExpiresAt)
	}
	if lifetime := time.Until(time.Unix(claims.ExpiresAt, 0)); lifetime < 23*time.Hour || lifetime > 25*time.Hour {
		t.Fatalf("token lifetime = %v", lifetime)
	}

	if reply := authenticateHost(t, hostA, relayInfo, first.Token); !reply.OK {
		t.Fatalf("host A auth reply = %+v", reply)
	}
	if reply := authenticateHost(t, hostB, relayInfo, second.Token); !reply.OK {
		t.Fatalf("host B auth reply = %+v", reply)
	}
	if err := reserveHost(t, hostA, relayInfo); err != nil {
		t.Fatalf("host A reserve: %v", err)
	}

	if reply := authenticateHost(t, hostC, relayInfo, first.Token); reply.OK || reply.Reason != "device_mismatch" {
		t.Fatalf("host C token/device mismatch reply = %+v", reply)
	}
	validForC, _, err := signer.SignAt("license-A", hostC.ID().String(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tampered := tamperSignature(validForC)
	expiredForC, _, err := signer.SignAt("license-A", hostC.ID().String(), time.Now().Add(-2*session.TokenTTL))
	if err != nil {
		t.Fatal(err)
	}
	algNone := rawAuthToken([]byte(signingKey), `{"alg":"none","typ":"JWT"}`,
		fmt.Sprintf(`{"sub":"license-A","device_id":%q,"iat":%d,"exp":%d}`, hostC.ID().String(), time.Now().Unix(), time.Now().Add(time.Hour).Unix()))
	authFailures := []struct {
		name   string
		line   string
		reason string
	}{
		{"missing token", "{}\n", "invalid_request"},
		{"empty token", "{\"token\":\"\"}\n", "invalid_request"},
		{"bad signature", fmt.Sprintf("{\"token\":%q}\n", tampered), "invalid_token"},
		{"alg none", fmt.Sprintf("{\"token\":%q}\n", algNone), "invalid_token"},
		{"expired", fmt.Sprintf("{\"token\":%q}\n", expiredForC), "expired"},
	}
	for _, tc := range authFailures {
		if reply := sendAuthLine(t, hostC, relayInfo, tc.line); reply.OK || reply.Reason != tc.reason {
			t.Fatalf("%s auth reply = %+v, want reason %s", tc.name, reply, tc.reason)
		}
	}
	assertReserveDenied(t, hostC, relayInfo)

	fake.setStatus(http.StatusInternalServerError)
	status, reply := postSession(t, baseURL, sessionBody("license-B", hostB.ID().String()))
	if status != http.StatusServiceUnavailable || reply.Error != "licensing_unavailable" {
		t.Fatalf("unavailable session status=%d reply=%+v", status, reply)
	}
	if err := reserveHost(t, hostB, relayInfo); err != nil {
		t.Fatalf("already-bound host B reserve after licensing failure: %v", err)
	}
	status, reply = postSession(t, baseURL, sessionBody("license-A", hostC.ID().String()))
	if status != http.StatusServiceUnavailable || reply.Error != "licensing_unavailable" {
		t.Fatalf("host C session on unavailable licensing status=%d reply=%+v", status, reply)
	}
	assertReserveDenied(t, hostC, relayInfo)

	payload := []byte("license-session-e2e-bidirectional-payload-8f21")
	receivedA := make(chan []byte, 1)
	hostA.SetStreamHandler(exchangeProtocol, func(s network.Stream) {
		defer s.Close()
		buf := make([]byte, len(payload))
		if _, err := io.ReadFull(s, buf); err != nil {
			receivedA <- nil
			return
		}
		if _, err := s.Write(buf); err != nil {
			receivedA <- nil
			return
		}
		receivedA <- buf
	})
	ctx, cancel := ctxWithTimeout(t, 10*time.Second)
	defer cancel()
	circuit := circuitAddr(t, wsPort, relayID, hostA.ID())
	if err := hostB.Connect(ctx, peerAddrInfo(hostA.ID(), circuit)); err != nil {
		t.Fatalf("relay circuit connect: %v", err)
	}
	stream, err := hostB.NewStream(network.WithAllowLimitedConn(ctx, "license-session-e2e"), hostA.ID(), exchangeProtocol)
	if err != nil {
		t.Fatalf("open relayed stream: %v", err)
	}
	if _, err := stream.Write(payload); err != nil {
		t.Fatalf("write relayed payload: %v", err)
	}
	echo := make([]byte, len(payload))
	if _, err := io.ReadFull(stream, echo); err != nil {
		t.Fatalf("read relayed echo: %v", err)
	}
	_ = stream.Close()
	if !bytes.Equal(echo, payload) {
		t.Fatalf("echo = %q, want %q", echo, payload)
	}
	select {
	case got := <-receivedA:
		if !bytes.Equal(got, payload) {
			t.Fatalf("host A received %q, want %q", got, payload)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host A did not receive relayed payload")
	}

	status, metricsBody := httpGetStatus(t, fmt.Sprintf("http://127.0.0.1:%d/metrics", mgmtPort))
	if status != http.StatusOK {
		t.Fatalf("metrics status = %d", status)
	}
	metrics := parseMetricsText(t, metricsBody)
	if metrics["cardmind_relay_forwarded_connections_total"] < 1 || metrics["cardmind_relay_forwarded_bytes_total"] < int64(len(payload)*2) {
		t.Fatalf("forwarding metrics = %v", metrics)
	}

	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d, stderr=%q", code, proc.stderr.String())
	}
	logs := proc.stdout.String() + proc.stderr.String()
	for name, value := range map[string]string{
		"license A":   "license-A",
		"license B":   "license-B",
		"verify key":  verifyKey,
		"signing key": signingKey,
		"token A":     first.Token,
		"token B":     second.Token,
	} {
		if strings.Contains(logs, value) {
			t.Fatalf("service logs leaked %s", name)
		}
	}
}

func tamperSignature(token string) string {
	parts := strings.Split(token, ".")
	signature := []byte(parts[2])
	if signature[0] == 'A' {
		signature[0] = 'B'
	} else {
		signature[0] = 'A'
	}
	return parts[0] + "." + parts[1] + "." + string(signature)
}

func TestDisabledSessionGatingKeepsStaticAllowlist(t *testing.T) {
	bin := relayBinary(t)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	if _, stderr, code := runCLI(t, bin, "init", "-key", keyPath); code != 0 {
		t.Fatalf("init failed: %d %s", code, stderr)
	}
	staticHost := newWSTestHost(t)
	otherHost := newWSTestHost(t)
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeStrictConfig(t, dir, wsPort, mgmtPort, keyPath, []string{staticHost.ID().String()})
	proc := startServeWithEnv(t, bin, cfgPath, nil)
	waitHealthz(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort), 10*time.Second)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", mgmtPort)
	status, reply := postSession(t, baseURL, sessionBody("license-A", staticHost.ID().String()))
	if status != http.StatusServiceUnavailable || reply.Error != "licensing_unavailable" {
		t.Fatalf("disabled session status=%d reply=%+v", status, reply)
	}
	relayID, err := peerDecode(strings.TrimSpace(readHealthzPeer(t, baseURL)))
	if err != nil {
		t.Fatal(err)
	}
	relayInfo := relayAddrInfo(t, wsPort, relayID)
	if err := reserveHost(t, staticHost, relayInfo); err != nil {
		t.Fatalf("static allowlist reserve with gating disabled: %v", err)
	}
	assertReserveDenied(t, otherHost, relayInfo)
	if code := proc.stop(t); code != 0 {
		t.Fatalf("serve exit = %d, stderr=%q", code, proc.stderr.String())
	}
}

func readHealthzPeer(t *testing.T, baseURL string) string {
	t.Helper()
	status, body := httpGetStatus(t, baseURL+"/healthz")
	if status != http.StatusOK {
		t.Fatalf("healthz status = %d", status)
	}
	var payload struct {
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("healthz body %q: %v", body, err)
	}
	return payload.PeerID
}
