package probe

import (
	"crypto/rand"
	"strings"
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

func testPeerID(t *testing.T) string {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func TestParseRelayAddrAcceptsPublicAndLoopbackForms(t *testing.T) {
	relayID := testPeerID(t)
	cases := []struct {
		name         string
		raw          string
		domain       string
		loopback     bool
		protoCode    int
		expectedBase string
		wantAnnounce string
	}{
		{
			name:         "public dns",
			raw:          "/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID,
			domain:       "relay.example.com",
			protoCode:    ma.P_DNS,
			expectedBase: "/dns/relay.example.com/tcp/443/tls/ws",
			wantAnnounce: "/dns/relay.example.com/tcp/443/tls/ws",
		},
		{
			name:         "public dns4 uppercase normalized",
			raw:          "/dns4/Relay.Example.COM/tcp/443/tls/ws/p2p/" + relayID,
			domain:       "relay.example.com",
			protoCode:    ma.P_DNS4,
			expectedBase: "/dns4/Relay.Example.COM/tcp/443/tls/ws",
			wantAnnounce: "/dns4/relay.example.com/tcp/443/tls/ws",
		},
		{
			name:         "public dns6",
			raw:          "/dns6/relay.example.com/tcp/443/tls/ws/p2p/" + relayID,
			domain:       "relay.example.com",
			protoCode:    ma.P_DNS6,
			expectedBase: "/dns6/relay.example.com/tcp/443/tls/ws",
			wantAnnounce: "/dns6/relay.example.com/tcp/443/tls/ws",
		},
		{
			name:         "loopback ipv4 with sni",
			raw:          "/ip4/127.0.0.1/tcp/4567/tls/sni/relay.example.com/ws/p2p/" + relayID,
			domain:       "relay.example.com",
			loopback:     true,
			protoCode:    ma.P_DNS,
			expectedBase: "/ip4/127.0.0.1/tcp/4567/tls/sni/relay.example.com/ws",
			wantAnnounce: "/dns/relay.example.com/tcp/443/tls/ws",
		},
		{
			name:         "loopback ipv6 with sni",
			raw:          "/ip6/::1/tcp/4567/tls/sni/relay.example.com/ws/p2p/" + relayID,
			domain:       "relay.example.com",
			loopback:     true,
			protoCode:    ma.P_DNS,
			expectedBase: "/ip6/::1/tcp/4567/tls/sni/relay.example.com/ws",
			wantAnnounce: "/dns/relay.example.com/tcp/443/tls/ws",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRelayAddr(tc.raw)
			if err != nil {
				t.Fatalf("ParseRelayAddr: %v", err)
			}
			if got.RelayID.String() != relayID {
				t.Fatalf("RelayID = %s, want %s", got.RelayID, relayID)
			}
			if got.Domain != tc.domain || got.Loopback != tc.loopback || got.AnnounceProtoCode != tc.protoCode {
				t.Fatalf("got domain=%q loopback=%v proto=%d", got.Domain, got.Loopback, got.AnnounceProtoCode)
			}
			if got.Base.String() != tc.expectedBase {
				t.Fatalf("Base = %s, want %s", got.Base, tc.expectedBase)
			}
			if got.ExpectedAnnounceAddr != tc.wantAnnounce {
				t.Fatalf("ExpectedAnnounceAddr = %s, want %s", got.ExpectedAnnounceAddr, tc.wantAnnounce)
			}
		})
	}
}

func TestParseRelayAddrRejectsInvalidForms(t *testing.T) {
	relayID := testPeerID(t)
	otherID := testPeerID(t)
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"malformed", "not-a-multiaddr"},
		{"plain ws", "/ip4/127.0.0.1/tcp/1234/ws/p2p/" + relayID},
		{"missing tls", "/dns/relay.example.com/tcp/443/ws/p2p/" + relayID},
		{"missing ws", "/dns/relay.example.com/tcp/443/tls/p2p/" + relayID},
		{"wss alias", "/dns/relay.example.com/tcp/443/wss/p2p/" + relayID},
		{"missing peer", "/dns/relay.example.com/tcp/443/tls/ws"},
		{"extra peer", "/dns/relay.example.com/tcp/443/tls/ws/p2p/" + relayID + "/p2p/" + otherID},
		{"invalid peer", "/dns/relay.example.com/tcp/443/tls/ws/p2p/not-a-peer"},
		{"public port 8443", "/dns/relay.example.com/tcp/8443/tls/ws/p2p/" + relayID},
		{"public port zero", "/dns/relay.example.com/tcp/0/tls/ws/p2p/" + relayID},
		{"public bad port", "/dns/relay.example.com/tcp/99999/tls/ws/p2p/" + relayID},
		{"public with sni", "/dns/relay.example.com/tcp/443/tls/sni/relay.example.com/ws/p2p/" + relayID},
		{"http path component", "/dns/relay.example.com/tcp/443/tls/ws/http-path/relay/p2p/" + relayID},
		{"reserved tld onion", "/dns/relay.onion/tcp/443/tls/ws/p2p/" + relayID},
		{"reserved tld localhost", "/dns/localhost/tcp/443/tls/ws/p2p/" + relayID},
		{"reserved tld local", "/dns/relay.local/tcp/443/tls/ws/p2p/" + relayID},
		{"reserved tld test", "/dns/relay.test/tcp/443/tls/ws/p2p/" + relayID},
		{"reserved tld invalid", "/dns/relay.invalid/tcp/443/tls/ws/p2p/" + relayID},
		{"reserved tld arpa", "/dns/relay.home.arpa/tcp/443/tls/ws/p2p/" + relayID},
		{"reserved tld internal", "/dns/relay.internal/tcp/443/tls/ws/p2p/" + relayID},
		{"reserved tld alt", "/dns/relay.alt/tcp/443/tls/ws/p2p/" + relayID},
		{"ip literal dns", "/dns/127.0.0.1/tcp/443/tls/ws/p2p/" + relayID},
		{"numeric tld", "/dns/relay.123/tcp/443/tls/ws/p2p/" + relayID},
		{"trailing dot", "/dns/relay.example.com./tcp/443/tls/ws/p2p/" + relayID},
		{"single label", "/dns/relay/tcp/443/tls/ws/p2p/" + relayID},
		{"empty label", "/dns/relay..example.com/tcp/443/tls/ws/p2p/" + relayID},
		{"hyphen label", "/dns/-relay.example.com/tcp/443/tls/ws/p2p/" + relayID},
		{"underscore label", "/dns/relay_x.example.com/tcp/443/tls/ws/p2p/" + relayID},
		{"long label", "/dns/" + strings.Repeat("a", 64) + ".example.com/tcp/443/tls/ws/p2p/" + relayID},
		{"loopback missing sni", "/ip4/127.0.0.1/tcp/1234/tls/ws/p2p/" + relayID},
		{"loopback port zero", "/ip4/127.0.0.1/tcp/0/tls/sni/relay.example.com/ws/p2p/" + relayID},
		{"loopback port too large", "/ip4/127.0.0.1/tcp/65536/tls/sni/relay.example.com/ws/p2p/" + relayID},
		{"loopback non loopback ipv4", "/ip4/192.0.2.1/tcp/1234/tls/sni/relay.example.com/ws/p2p/" + relayID},
		{"loopback non loopback ipv6", "/ip6/2001:db8::1/tcp/1234/tls/sni/relay.example.com/ws/p2p/" + relayID},
		{"loopback reserved sni", "/ip4/127.0.0.1/tcp/1234/tls/sni/relay.local/ws/p2p/" + relayID},
		{"loopback ip literal sni", "/ip4/127.0.0.1/tcp/1234/tls/sni/127.0.0.1/ws/p2p/" + relayID},
		{"loopback extra peer", "/ip4/127.0.0.1/tcp/1234/tls/sni/relay.example.com/ws/p2p/" + relayID + "/p2p/" + otherID},
		{"wrong order", "/ip4/127.0.0.1/tcp/1234/tls/ws/sni/relay.example.com/p2p/" + relayID},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseRelayAddr(tc.raw); err == nil {
				t.Fatalf("ParseRelayAddr(%q) accepted invalid form", tc.raw)
			}
		})
	}
}

func TestRelayLayoutHelpers(t *testing.T) {
	proto := func(code int) ma.Protocol { return ma.ProtocolWithCode(code) }
	publicBase := []ma.Protocol{proto(ma.P_DNS), proto(ma.P_TCP), proto(ma.P_TLS), proto(ma.P_WS), proto(ma.P_P2P)}
	if !validPublicLayout(publicBase) {
		t.Fatal("valid public layout rejected")
	}
	for i := 1; i < len(publicBase); i++ {
		bad := append([]ma.Protocol(nil), publicBase...)
		bad[i] = proto(ma.P_SNI)
		if validPublicLayout(bad) {
			t.Fatalf("public layout accepted wrong proto at %d", i)
		}
	}
	loopBase := []ma.Protocol{proto(ma.P_IP4), proto(ma.P_TCP), proto(ma.P_TLS), proto(ma.P_SNI), proto(ma.P_WS), proto(ma.P_P2P)}
	if !validLoopbackLayout(loopBase) {
		t.Fatal("valid loopback layout rejected")
	}
	for i := 1; i < len(loopBase); i++ {
		bad := append([]ma.Protocol(nil), loopBase...)
		replacement := ma.P_DNS
		if loopBase[i].Code == ma.P_DNS {
			replacement = ma.P_TCP
		}
		bad[i] = proto(replacement)
		if validLoopbackLayout(bad) {
			t.Fatalf("loopback layout accepted wrong proto at %d", i)
		}
	}
	if !isDNSProtocol(ma.P_DNS) || !isDNSProtocol(ma.P_DNS4) || !isDNSProtocol(ma.P_DNS6) || isDNSProtocol(ma.P_TCP) {
		t.Fatal("isDNSProtocol decisions wrong")
	}
	if !isIPProtocol(ma.P_IP4) || !isIPProtocol(ma.P_IP6) || isIPProtocol(ma.P_TCP) {
		t.Fatal("isIPProtocol decisions wrong")
	}
	relayID := testPeerID(t)
	for _, port := range []string{"1", "443", "65535"} {
		addr, err := ma.NewMultiaddr("/ip4/127.0.0.1/tcp/" + port + "/tls/sni/relay.example.com/ws/p2p/" + relayID)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateLoopbackPort(addr); err != nil {
			t.Fatalf("port %s rejected: %v", port, err)
		}
	}
	for _, port := range []string{"0", "65536"} {
		addr, err := ma.NewMultiaddr("/ip4/127.0.0.1/tcp/" + port + "/tls/sni/relay.example.com/ws/p2p/" + relayID)
		if err != nil {
			continue
		}
		if err := validateLoopbackPort(addr); err == nil {
			t.Fatalf("port %s accepted", port)
		}
	}
	if err := checkDomainShape(""); err == nil {
		t.Fatal("empty domain shape accepted")
	}
	if err := checkDomainShape(strings.Repeat("a", 250) + ".com"); err == nil {
		t.Fatal("254-char domain shape accepted")
	}
	if err := checkDomainShape("relay.example.com."); err == nil {
		t.Fatal("trailing dot domain shape accepted")
	}
	if err := checkDomainShape("relay.example.com"); err != nil {
		t.Fatalf("valid domain shape rejected: %v", err)
	}
	exact253 := strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 61)
	if len(exact253) != 253 || checkDomainShape(exact253) != nil {
		t.Fatalf("253-char domain rejected")
	}
	base, id, err := splitRelayPeer(ma.StringCast("/ip4/127.0.0.1/tcp/1/p2p/" + relayID))
	if err != nil || base.String() != "/ip4/127.0.0.1/tcp/1" || id.String() != relayID {
		t.Fatalf("splitRelayPeer valid = %v/%v/%v", base, id, err)
	}
	if _, _, err := splitRelayPeer(ma.StringCast("/ip4/127.0.0.1/tcp/1")); err == nil {
		t.Fatal("splitRelayPeer accepted non-peer last component")
	}
}

func TestValidatePublicDomainEdges(t *testing.T) {
	valid := []string{"a.b", "relay.example.com", "x-y.example.com", "a1.example.com", "relay.example", "RELAY.EXAMPLE.COM"}
	for _, host := range valid {
		if err := validatePublicDomain(host); err != nil {
			t.Fatalf("validatePublicDomain(%q) = %v", host, err)
		}
	}
	invalid := []string{"", "localhost", "relay.123", "127.0.0.1", "relay.onion", "relay.localhost", "a." + strings.Repeat("b", 64) + ".example.com", "a_b.example.com", "relay.example.com.", strings.Repeat("a", 64) + ".example.com"}
	for _, host := range invalid {
		if err := validatePublicDomain(host); err == nil {
			t.Fatalf("validatePublicDomain(%q) accepted invalid domain", host)
		}
	}
	if !allDigits("12345") || allDigits("12a") || allDigits("") {
		t.Fatal("allDigits edge cases wrong")
	}
	for _, tld := range []string{"localhost", "local", "test", "invalid", "arpa", "internal", "onion", "alt"} {
		if !isReservedTLD(tld) {
			t.Fatalf("isReservedTLD(%q) = false", tld)
		}
	}
	if isReservedTLD("com") || isReservedTLD("example") {
		t.Fatal("isReservedTLD marked public TLD reserved")
	}
}
