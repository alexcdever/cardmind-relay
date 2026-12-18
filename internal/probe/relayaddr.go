package probe

import (
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"

	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

const (
	// DefaultBytes is the default bidirectional payload size for dial.
	DefaultBytes = 4096
	// MinBytes is the smallest accepted payload size for dial.
	MinBytes = 64
	// MaxBytes keeps both directions below the relay default circuit limit.
	MaxBytes = 131072
)

var (
	dnsLabelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	reservedTLDs    = map[string]bool{
		"localhost": true, "local": true, "test": true, "invalid": true,
		"arpa": true, "internal": true, "onion": true, "alt": true,
	}
)

// RelayAddr is the validated explicit WSS relay multiaddr.
type RelayAddr struct {
	Base                 ma.Multiaddr
	RelayID              peer.ID
	Domain               string
	AnnounceProtoCode    int
	Loopback             bool
	ExpectedAnnounceAddr string
}

// ParseRelayAddr validates an explicit TLS+WebSocket relay multiaddr that
// ends in exactly one /p2p/<relayPeerID>.
func ParseRelayAddr(raw string) (RelayAddr, error) {
	addr, err := ma.NewMultiaddr(raw)
	if err != nil {
		return RelayAddr{}, errors.New("relay must be a valid multiaddr")
	}
	protos := addr.Protocols()
	if len(protos) == 5 && isDNSProtocol(protos[0].Code) {
		return parsePublicRelayAddr(addr, protos)
	}
	if len(protos) == 6 && isIPProtocol(protos[0].Code) {
		return parseLoopbackRelayAddr(addr, protos)
	}
	return RelayAddr{}, errors.New("relay must be a TLS+WS multiaddr with one relay peer ID")
}

func isIPProtocol(code int) bool {
	return code == ma.P_IP4 || code == ma.P_IP6
}

func validPublicLayout(protos []ma.Protocol) bool {
	return protos[1].Code == ma.P_TCP && protos[2].Code == ma.P_TLS && protos[3].Code == ma.P_WS && protos[4].Code == ma.P_P2P
}

func validLoopbackLayout(protos []ma.Protocol) bool {
	return protos[1].Code == ma.P_TCP && protos[2].Code == ma.P_TLS && protos[3].Code == ma.P_SNI && protos[4].Code == ma.P_WS && protos[5].Code == ma.P_P2P
}

func parsePublicRelayAddr(addr ma.Multiaddr, protos []ma.Protocol) (RelayAddr, error) {
	if !validPublicLayout(protos) {
		return RelayAddr{}, errors.New("relay public form must be dns/tcp/443/tls/ws/p2p")
	}
	host, err := addr.ValueForProtocol(protos[0].Code)
	if err != nil || validatePublicDomain(host) != nil {
		return RelayAddr{}, errors.New("relay domain must be a public DNS name")
	}
	port, err := addr.ValueForProtocol(ma.P_TCP)
	if err != nil || port != "443" {
		return RelayAddr{}, errors.New("relay public form must use tcp/443")
	}
	base, relayID, err := splitRelayPeer(addr)
	if err != nil {
		return RelayAddr{}, err
	}
	domain := strings.ToLower(host)
	return RelayAddr{
		Base:                 base,
		RelayID:              relayID,
		Domain:               domain,
		AnnounceProtoCode:    protos[0].Code,
		ExpectedAnnounceAddr: "/" + protoNameForCode(protos[0].Code) + "/" + domain + "/tcp/443/tls/ws",
	}, nil
}

func parseLoopbackRelayAddr(addr ma.Multiaddr, protos []ma.Protocol) (RelayAddr, error) {
	if !validLoopbackLayout(protos) {
		return RelayAddr{}, errors.New("relay loopback form must be loopback/tcp/<port>/tls/sni/<domain>/ws/p2p")
	}
	if err := validateLoopbackHost(addr, protos[0].Code); err != nil {
		return RelayAddr{}, err
	}
	if err := validateLoopbackPort(addr); err != nil {
		return RelayAddr{}, err
	}
	sni, err := addr.ValueForProtocol(ma.P_SNI)
	if err != nil || validatePublicDomain(sni) != nil {
		return RelayAddr{}, errors.New("relay SNI must be a public DNS name")
	}
	base, relayID, err := splitRelayPeer(addr)
	if err != nil {
		return RelayAddr{}, err
	}
	domain := strings.ToLower(sni)
	return RelayAddr{
		Base:                 base,
		RelayID:              relayID,
		Domain:               domain,
		AnnounceProtoCode:    ma.P_DNS,
		Loopback:             true,
		ExpectedAnnounceAddr: "/dns/" + domain + "/tcp/443/tls/ws",
	}, nil
}

func splitRelayPeer(addr ma.Multiaddr) (ma.Multiaddr, peer.ID, error) {
	base, last := ma.SplitLast(addr)
	if last == nil {
		return nil, "", errors.New("relay must end with one relay peer ID")
	}
	id, err := peer.Decode(last.Value())
	if err != nil || id == "" {
		return nil, "", errors.New("relay peer ID is invalid")
	}
	return base, id, nil
}

func isDNSProtocol(code int) bool {
	return code == ma.P_DNS || code == ma.P_DNS4 || code == ma.P_DNS6
}

func protoNameForCode(code int) string {
	switch code {
	case ma.P_DNS4:
		return "dns4"
	case ma.P_DNS6:
		return "dns6"
	default:
		return "dns"
	}
}

func validateLoopbackHost(addr ma.Multiaddr, code int) error {
	value, err := addr.ValueForProtocol(code)
	if err != nil {
		return errors.New("relay loopback host invalid")
	}
	if code == ma.P_IP4 {
		if value != "127.0.0.1" {
			return errors.New("relay loopback form must use 127.0.0.1")
		}
		return nil
	}
	ip := net.ParseIP(value)
	if ip == nil || !ip.Equal(net.IPv6loopback) {
		return errors.New("relay loopback form must use ::1")
	}
	return nil
}

func validateLoopbackPort(addr ma.Multiaddr) error {
	raw, err := addr.ValueForProtocol(ma.P_TCP)
	if err != nil {
		return errors.New("relay tcp port is invalid")
	}
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return errors.New("relay tcp port out of range")
	}
	return nil
}

func validatePublicDomain(host string) error {
	if err := checkDomainShape(host); err != nil {
		return err
	}
	lower := strings.ToLower(host)
	if net.ParseIP(lower) != nil {
		return errors.New("domain must not be an IP")
	}
	return checkDomainLabels(strings.Split(lower, "."))
}

func checkDomainShape(host string) error {
	if host == "" || len(host) > 253 || strings.HasSuffix(host, ".") {
		return errors.New("domain shape invalid")
	}
	return nil
}

func checkDomainLabels(labels []string) error {
	if len(labels) < 2 {
		return errors.New("domain must have at least two labels")
	}
	tld := labels[len(labels)-1]
	if isReservedTLD(tld) || allDigits(tld) {
		return errors.New("domain TLD is not public")
	}
	for _, label := range labels {
		if !dnsLabelPattern.MatchString(label) {
			return errors.New("domain label invalid")
		}
	}
	return nil
}

func isReservedTLD(tld string) bool {
	return reservedTLDs[tld]
}

func allDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
