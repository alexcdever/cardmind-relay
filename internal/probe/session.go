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

type verifiedConn struct {
	logicalTransport   string
	logicalSecurity    string
	connStateTransport string
	connStateSecurity  string
}

type connInfo struct {
	remotePeer         peer.ID
	expected           peer.ID
	limited            bool
	remoteAddr         string
	connStateTransport string
	connStateSecurity  string
}

func connInfoFrom(conn network.Conn, expected peer.ID) connInfo {
	state := conn.ConnState()
	return connInfo{
		remotePeer:         conn.RemotePeer(),
		expected:           expected,
		limited:            conn.Stat().Limited,
		remoteAddr:         conn.RemoteMultiaddr().String(),
		connStateTransport: state.Transport,
		connStateSecurity:  string(state.Security),
	}
}

func validateExchangeConn(info connInfo, inbound bool) (verifiedConn, error) {
	if err := validateConnBasics(info); err != nil {
		return verifiedConn{}, err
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

func verifiedConnFor(info connInfo, secure string) verifiedConn {
	return verifiedConn{
		logicalTransport:   "p2p-circuit",
		logicalSecurity:    secure,
		connStateTransport: info.connStateTransport,
		connStateSecurity:  info.connStateSecurity,
	}
}

func validateInboundConn(info connInfo) (verifiedConn, error) {
	secure := string(noise.ID)
	switch {
	case info.connStateTransport != "p2p-circuit" && info.connStateTransport != "tcp":
		return verifiedConn{}, fmt.Errorf("unexpected transport %q", info.connStateTransport)
	case info.connStateSecurity != secure:
		return verifiedConn{}, fmt.Errorf("inbound security %q is not noise", info.connStateSecurity)
	}
	return verifiedConnFor(info, secure), nil
}

func validateOutboundConn(info connInfo) (verifiedConn, error) {
	secure := string(noise.ID)
	if info.connStateTransport != "p2p-circuit" {
		return verifiedConn{}, fmt.Errorf("unexpected transport %q", info.connStateTransport)
	}
	if info.connStateSecurity != "" && info.connStateSecurity != secure {
		return verifiedConn{}, fmt.Errorf("unexpected security %q", info.connStateSecurity)
	}
	return verifiedConnFor(info, secure), nil
}

func newOutcome(conn verifiedConn, addrs []string, stats ExchangeStats) Outcome {
	return Outcome{
		Path:               "/p2p-circuit",
		Limited:            true,
		Transport:          conn.logicalTransport,
		Security:           conn.logicalSecurity,
		ConnStateTransport: conn.connStateTransport,
		ConnStateSecurity:  conn.connStateSecurity,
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
	conn, err := validateExchangeConn(connInfoFrom(stream.Conn(), expected), true)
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
	return newOutcome(conn, directListenAddrs(h), stats), nil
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
	candidate, err := validateDialConnection(h, expected)
	if err != nil {
		return Outcome{}, err
	}
	stream, err := openDialExchangeStream(ctx, h, expected)
	if err != nil {
		return Outcome{}, err
	}
	conn, err := validateDialStream(stream, expected, candidate)
	if err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	stats, err := exchangeDialStream(ctx, stream, bytesLen)
	if err != nil {
		return Outcome{}, err
	}
	return newOutcome(conn, directListenAddrs(h), stats), nil
}

func circuitAddr(relay RelayAddr, expected peer.ID) (ma.Multiaddr, error) {
	raw := relay.Base.String() + "/p2p/" + relay.RelayID.String() + "/p2p-circuit/p2p/" + expected.String()
	addr, err := ma.NewMultiaddr(raw)
	if err != nil {
		return nil, errors.New("build circuit address failed")
	}
	return addr, nil
}

func validateDialConnection(h host.Host, expected peer.ID) (connInfo, error) {
	conns := h.Network().ConnsToPeer(expected)
	if len(conns) != 1 {
		return connInfo{}, errors.New("unexpected relayed connection count")
	}
	info := connInfoFrom(conns[0], expected)
	if _, err := validateExchangeConn(info, false); err != nil {
		return connInfo{}, err
	}
	return info, nil
}

func validateDialStream(stream network.Stream, expected peer.ID, candidate connInfo) (verifiedConn, error) {
	return validateDialConns(candidate, connInfoFrom(stream.Conn(), expected))
}

func validateDialConns(candidate, actual connInfo) (verifiedConn, error) {
	conn, err := validateExchangeConn(actual, false)
	if err != nil {
		return verifiedConn{}, err
	}
	if actual != candidate {
		return verifiedConn{}, errors.New("exchange stream connection mismatch")
	}
	return conn, nil
}

func openDialExchangeStream(ctx context.Context, h host.Host, expected peer.ID) (network.Stream, error) {
	streamCtx := network.WithAllowLimitedConn(ctx, "probe exchange")
	streamCtx = network.WithNoDial(streamCtx, "relay connection established")
	stream, err := h.NewStream(streamCtx, expected, ExchangeProtocol)
	if err != nil {
		return nil, errors.New("open exchange stream failed")
	}
	return stream, nil
}

func exchangeDialStream(ctx context.Context, stream network.Stream, bytesLen int) (ExchangeStats, error) {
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

func dialExchangeStream(ctx context.Context, h host.Host, expected peer.ID, bytesLen int) (ExchangeStats, error) {
	stream, err := openDialExchangeStream(ctx, h, expected)
	if err != nil {
		return ExchangeStats{}, err
	}
	return exchangeDialStream(ctx, stream, bytesLen)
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
