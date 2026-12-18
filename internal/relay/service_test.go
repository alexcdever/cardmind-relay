package relay

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/identity"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/net/swarm"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
	ma "github.com/multiformats/go-multiaddr"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func testConfig(t *testing.T, wsPort, mgmtPort int) (config.Config, identity.Identity) {
	t.Helper()
	return testConfigLimits(t, wsPort, mgmtPort, nil)
}

func testConfigLimits(t *testing.T, wsPort, mgmtPort int, limits map[string]any) (config.Config, identity.Identity) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.key")
	if _, err := identity.Init(keyPath); err != nil {
		t.Fatal(err)
	}
	id, err := identity.Load(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	cfgMap := map[string]any{
		"listen":            fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", wsPort),
		"announce":          "/dns/relay.p04.example/tcp/443/tls/ws",
		"key_file":          keyPath,
		"management_listen": fmt.Sprintf("127.0.0.1:%d", mgmtPort),
		"allowed_peers":     []string{id.ID.String()},
	}
	if limits != nil {
		cfgMap["limits"] = limits
	}
	body, err := json.Marshal(cfgMap)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "relay.json")
	if err := os.WriteFile(cfgPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, id
}

func httpGet(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var b strings.Builder
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			b.Write(buf[:n])
		}
		if err != nil {
			break
		}
	}
	return resp.StatusCode, b.String(), resp.Header
}

func TestMain(m *testing.M) {
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		_ = os.Unsetenv(key)
	}
	os.Exit(m.Run())
}

func TestServiceStartHealthMetricsAndClose(t *testing.T) {
	wsPort, mgmtPort := freePort(t), freePort(t)
	cfg, id := testConfig(t, wsPort, mgmtPort)
	svc := New(cfg, id)
	if err := svc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if svc.Metrics() == nil {
		t.Fatal("Metrics returned nil")
	}
	if got := svc.Metrics().Render(cfg.Limits); !strings.Contains(got, "cardmind_relay_active 1") {
		t.Fatalf("relay active metric missing after Start: %q", got)
	}
	code, body, header := httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort))
	if code != http.StatusOK || !strings.HasPrefix(header.Get("Content-Type"), "application/json") {
		t.Fatalf("healthz = %d %q", code, body)
	}
	var health struct {
		Status string `json:"status"`
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal([]byte(body), &health); err != nil {
		t.Fatalf("healthz JSON: %v", err)
	}
	if health.Status != "ok" || health.PeerID != id.ID.String() {
		t.Fatalf("healthz body = %+v", health)
	}
	code, body, _ = httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/metrics", mgmtPort))
	if code != http.StatusOK || !strings.Contains(body, "cardmind_relay_forwarded_bytes_total 0") {
		t.Fatalf("metrics = %d %q", code, body)
	}
	code, _, _ = httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/unknown", mgmtPort))
	if code != http.StatusNotFound {
		t.Fatalf("unknown management endpoint = %d", code)
	}
	code, body, _ = httpGet(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", wsPort))
	if code == http.StatusOK || strings.Contains(body, "peer_id") {
		t.Fatalf("WS port exposed management endpoint: %d %q", code, body)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := svc.Metrics().Render(cfg.Limits); !strings.Contains(got, "cardmind_relay_active 0") {
		t.Fatalf("relay active metric missing after Close: %q", got)
	}
	if err := svc.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	for _, port := range []int{wsPort, mgmtPort} {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatalf("port %d not released: %v", port, err)
		}
		_ = ln.Close()
	}
}

func TestServiceRejectsBusyPorts(t *testing.T) {
	t.Run("busy management port", func(t *testing.T) {
		wsPort, mgmtPort := freePort(t), freePort(t)
		blocker, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", mgmtPort))
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Close()
		cfg, id := testConfig(t, wsPort, mgmtPort)
		svc := New(cfg, id)
		if err := svc.Start(); err == nil {
			_ = svc.Close()
			t.Fatal("Start succeeded with busy management port")
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", wsPort))
		if err != nil {
			t.Fatalf("WS port leaked after failed Start: %v", err)
		}
		_ = ln.Close()
	})
	t.Run("busy ws port", func(t *testing.T) {
		wsPort, mgmtPort := freePort(t), freePort(t)
		blocker, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", wsPort))
		if err != nil {
			t.Fatal(err)
		}
		defer blocker.Close()
		cfg, id := testConfig(t, wsPort, mgmtPort)
		svc := New(cfg, id)
		if err := svc.Start(); err == nil {
			_ = svc.Close()
			t.Fatal("Start succeeded with busy WS port")
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", mgmtPort))
		if err != nil {
			t.Fatalf("management port leaked after failed Start: %v", err)
		}
		_ = ln.Close()
	})
}

func newClientHost(t *testing.T) libp2pHost {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	client, err := libp2p.New(
		libp2p.Identity(priv),
		libp2p.NoListenAddrs,
		libp2p.Transport(ws.New),
		libp2p.Security(noise.ID, noise.New),
		libp2p.DisableRelay(),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
	if err != nil {
		t.Fatalf("client host: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return libp2pHost{client}
}

type libp2pHost struct {
	host.Host
}

func relayPeerInfo(t *testing.T, wsPort int, id peer.ID) peer.AddrInfo {
	t.Helper()
	addr, err := ma.NewMultiaddr(fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws/p2p/%s", wsPort, id))
	if err != nil {
		t.Fatal(err)
	}
	ai, err := peer.AddrInfoFromP2pAddr(addr)
	if err != nil {
		t.Fatal(err)
	}
	return *ai
}

func TestServiceDisablesPingProtocol(t *testing.T) {
	wsPort, mgmtPort := freePort(t), freePort(t)
	cfg, id := testConfig(t, wsPort, mgmtPort)
	svc := New(cfg, id)
	if err := svc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer svc.Close()
	client := newClientHost(t)
	ai := relayPeerInfo(t, wsPort, id.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Connect(ctx, ai); err != nil {
		t.Fatalf("connect to relay: %v", err)
	}
	stream, err := client.NewStream(ctx, id.ID, "/ipfs/ping/1.0.0")
	if err == nil {
		_ = stream.Reset()
		t.Fatal("relay answered ping protocol, want it disabled")
	}
}

func newListeningWSClient(t *testing.T) host.Host {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	listenAddr, err := ma.NewMultiaddr("/ip4/127.0.0.1/tcp/0/ws")
	if err != nil {
		t.Fatal(err)
	}
	h, err := libp2p.New(
		libp2p.Identity(priv),
		libp2p.ListenAddrs(listenAddr),
		libp2p.Transport(ws.New),
		libp2p.Security(noise.ID, noise.New),
		libp2p.DisableRelay(),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
	if err != nil {
		t.Fatalf("listening client host: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func TestServiceHostBlocksOutboundDials(t *testing.T) {
	wsPort, mgmtPort := freePort(t), freePort(t)
	cfg, id := testConfig(t, wsPort, mgmtPort)
	svc := New(cfg, id)
	if err := svc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer svc.Close()
	target := newListeningWSClient(t)
	addrs := target.Network().ListenAddresses()
	if len(addrs) == 0 {
		t.Fatal("target has no listen addresses")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := svc.host.Connect(ctx, peer.AddrInfo{ID: target.ID(), Addrs: addrs})
	if err == nil {
		t.Fatalf("relay host dialed outbound to %s, want gater refusal", target.ID())
	}
	if conns := target.Network().Conns(); len(conns) != 0 {
		t.Fatalf("target received %d inbound connection(s) from relay, want none", len(conns))
	}
	if svc.host.Network().Connectedness(target.ID()) == network.Connected {
		t.Fatal("relay host reported outbound connection despite gater")
	}
}

func TestServiceEnforcesConnectionLimit(t *testing.T) {
	wsPort, mgmtPort := freePort(t), freePort(t)
	cfg, id := testConfigLimits(t, wsPort, mgmtPort, map[string]any{
		"max_connections":  1,
		"max_streams":      32,
		"max_memory_bytes": 16 << 20,
	})
	svc := New(cfg, id)
	if err := svc.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer svc.Close()
	clientA := newClientHost(t)
	clientB := newClientHost(t)
	ai := relayPeerInfo(t, wsPort, id.ID)
	ctxA, cancelA := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancelA()
	if err := clientA.Connect(ctxA, ai); err != nil {
		t.Fatalf("first connection: %v", err)
	}
	ctxB, cancelB := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelB()
	if err := clientB.Connect(ctxB, ai); err == nil {
		t.Fatal("second connection succeeded despite max_connections=1")
	}
	_ = clientA.Network().ClosePeer(id.ID)
	deadline := time.Now().Add(3 * time.Second)
	for {
		clientB.Network().(*swarm.Swarm).Backoff().Clear(id.ID)
		ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		err := clientB.Connect(ctx, ai)
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("second connection did not recover after first closed: %v", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if svc.Metrics().Render(cfg.Limits) == "" {
		t.Fatal("empty metrics render")
	}
}
