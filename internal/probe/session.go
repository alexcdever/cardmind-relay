package probe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ma "github.com/multiformats/go-multiaddr"
)

// Outcome is the verified result of one probe endpoint session.
type Outcome struct {
	Path               string
	Limited            bool
	Transport          string
	Security           string
	ConnStateTransport string
	ConnStateSecurity  string
	ListenAddrs        []string
	SentBytes          int
	ReceivedBytes      int
	EchoedBytes        int
	Verified           bool
}

type connInfo struct {
	remotePeer peer.ID
	expected   peer.ID
	limited    bool
	remoteAddr string
	transport  string
	security   string
}

func connInfoFrom(conn network.Conn, expected peer.ID) connInfo {
	state := conn.ConnState()
	return connInfo{
		remotePeer: conn.RemotePeer(),
		expected:   expected,
		limited:    conn.Stat().Limited,
		remoteAddr: conn.RemoteMultiaddr().String(),
		transport:  state.Transport,
		security:   string(state.Security),
	}
}

func validateExchangeConn(info connInfo, inbound bool) (string, string, error) {
	if err := validateConnBasics(info); err != nil {
		return "", "", err
	}
	if inbound {
		return validateInboundConn(info)
	}
	return validateOutboundConn(info)
}

func validateConnBasics(info connInfo) error {
	if info.remotePeer != info.expected {
		return errors.New("remote peer mismatch")
	}
	if !info.limited {
		return errors.New("connection is not limited")
	}
	if !strings.Contains(info.remoteAddr, "/p2p-circuit") {
		return errors.New("connection path is not relayed")
	}
	return nil
}

func validateInboundConn(info connInfo) (string, string, error) {
	secure := string(noise.ID)
	if info.transport != "p2p-circuit" && info.transport != "tcp" {
		return "", "", fmt.Errorf("unexpected transport %q", info.transport)
	}
	if info.security != secure {
		return "", "", fmt.Errorf("inbound security %q is not noise", info.security)
	}
	return "p2p-circuit", secure, nil
}

func validateOutboundConn(info connInfo) (string, string, error) {
	secure := string(noise.ID)
	if info.transport != "p2p-circuit" {
		return "", "", fmt.Errorf("unexpected transport %q", info.transport)
	}
	if info.security != "" && info.security != secure {
		return "", "", fmt.Errorf("unexpected security %q", info.security)
	}
	return "p2p-circuit", secure, nil
}

func newOutcome(transport, security, rawTransport, rawSecurity string, addrs []string, stats ExchangeStats) Outcome {
	return Outcome{
		Path:               "/p2p-circuit",
		Limited:            true,
		Transport:          transport,
		Security:           security,
		ConnStateTransport: rawTransport,
		ConnStateSecurity:  rawSecurity,
		ListenAddrs:        addrs,
		SentBytes:          stats.SentBytes,
		ReceivedBytes:      stats.ReceivedBytes,
		EchoedBytes:        stats.EchoedBytes,
		Verified:           true,
	}
}

// ListenSession validates the inbound limited circuit connection and runs the
// listener side of the exchange protocol.
func ListenSession(ctx context.Context, h host.Host, stream network.Stream, expected peer.ID) (Outcome, error) {
	info := connInfoFrom(stream.Conn(), expected)
	transport, security, err := validateExchangeConn(info, true)
	if err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	stats, err := listenExchangeStream(ctx, stream)
	if err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	if err := finishListenerStream(stream); err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	_ = stream.Close()
	return newOutcome(transport, security, info.transport, info.security, directListenAddrs(h), stats), nil
}

func finishListenerStream(stream network.Stream) error {
	var one [1]byte
	for {
		n, err := stream.Read(one[:])
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return errors.New("dialer did not close the stream cleanly")
		}
		if n > 0 {
			return errors.New("unexpected trailing data after done")
		}
	}
}

func listenExchangeStream(ctx context.Context, stream network.Stream) (ExchangeStats, error) {
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	}
	return runListenerExchange(stream)
}

// DialSession connects to the expected peer through the circuit relay path and
// runs the dialer side of the exchange protocol.
func DialSession(ctx context.Context, h host.Host, relay RelayAddr, expected peer.ID, bytesLen int) (Outcome, error) {
	circuit, err := circuitAddr(relay, expected)
	if err != nil {
		return Outcome{}, err
	}
	if err := h.Connect(ctx, peer.AddrInfo{ID: expected, Addrs: []ma.Multiaddr{circuit}}); err != nil {
		return Outcome{}, errors.New("connect remote via relay failed")
	}
	info, transport, security, err := validateDialConnection(h, expected)
	if err != nil {
		return Outcome{}, err
	}
	stats, err := dialExchangeStream(ctx, h, expected, bytesLen)
	if err != nil {
		return Outcome{}, err
	}
	return newOutcome(transport, security, info.transport, info.security, directListenAddrs(h), stats), nil
}

func circuitAddr(relay RelayAddr, expected peer.ID) (ma.Multiaddr, error) {
	raw := relay.Base.String() + "/p2p/" + relay.RelayID.String() + "/p2p-circuit/p2p/" + expected.String()
	addr, err := ma.NewMultiaddr(raw)
	if err != nil {
		return nil, errors.New("build circuit address failed")
	}
	return addr, nil
}

func validateDialConnection(h host.Host, expected peer.ID) (connInfo, string, string, error) {
	conns := h.Network().ConnsToPeer(expected)
	if len(conns) != 1 {
		return connInfo{}, "", "", errors.New("unexpected relayed connection count")
	}
	info := connInfoFrom(conns[0], expected)
	transport, security, err := validateExchangeConn(info, false)
	if err != nil {
		return connInfo{}, "", "", err
	}
	return info, transport, security, nil
}

func dialExchangeStream(ctx context.Context, h host.Host, expected peer.ID, bytesLen int) (ExchangeStats, error) {
	streamCtx := network.WithAllowLimitedConn(ctx, "probe exchange")
	streamCtx = network.WithNoDial(streamCtx, "relay connection established")
	stream, err := h.NewStream(streamCtx, expected, ExchangeProtocol)
	if err != nil {
		return ExchangeStats{}, errors.New("open exchange stream failed")
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	}
	stats, err := runDialExchange(stream, bytesLen)
	if err != nil {
		stream.Reset()
		return ExchangeStats{}, err
	}
	if err := finishDialStream(stream); err != nil {
		stream.Reset()
		return ExchangeStats{}, err
	}
	_ = stream.Close()
	return stats, nil
}

func finishDialStream(stream network.Stream) error {
	if err := stream.CloseWrite(); err != nil {
		return errors.New("close write failed")
	}
	var one [1]byte
	for {
		n, err := stream.Read(one[:])
		if err != nil {
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				return errors.New("listener did not close the stream")
			}
			return nil
		}
		if n > 0 {
			return errors.New("unexpected trailing data after done")
		}
	}
}

func directListenAddrs(h host.Host) []string {
	out := []string{}
	for _, addr := range h.Network().ListenAddresses() {
		if addr.String() != "/p2p-circuit" {
			out = append(out, addr.String())
		}
	}
	return out
}
