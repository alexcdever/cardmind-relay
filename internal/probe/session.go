package probe

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ma "github.com/multiformats/go-multiaddr"
)

// Outcome is the verified result of one probe endpoint session.
type Outcome struct {
	Path          string
	Limited       bool
	Transport     string
	Security      string
	ListenAddrs   []string
	SentBytes     int
	ReceivedBytes int
	EchoedBytes   int
	Verified      bool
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
	if info.remotePeer != info.expected {
		return "", "", errors.New("remote peer mismatch")
	}
	if !info.limited {
		return "", "", errors.New("connection is not limited")
	}
	if !strings.Contains(info.remoteAddr, "/p2p-circuit") {
		return "", "", errors.New("connection path is not relayed")
	}
	secure := string(noise.ID)
	if inbound {
		if info.transport != "p2p-circuit" && info.transport != "tcp" {
			return "", "", fmt.Errorf("unexpected transport %q", info.transport)
		}
		if info.security != secure {
			return "", "", fmt.Errorf("inbound security %q is not noise", info.security)
		}
		return "p2p-circuit", secure, nil
	}
	if info.transport != "p2p-circuit" {
		return "", "", fmt.Errorf("unexpected transport %q", info.transport)
	}
	if info.security != "" && info.security != secure {
		return "", "", fmt.Errorf("unexpected security %q", info.security)
	}
	return "p2p-circuit", secure, nil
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
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	}
	stats, err := runListenerExchange(stream)
	if err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	addrs, err := directListenAddrs(h)
	if err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	_ = stream.Close()
	return Outcome{
		Path:          "/p2p-circuit",
		Limited:       true,
		Transport:     transport,
		Security:      security,
		ListenAddrs:   addrs,
		SentBytes:     stats.SentBytes,
		ReceivedBytes: stats.ReceivedBytes,
		EchoedBytes:   stats.EchoedBytes,
		Verified:      true,
	}, nil
}

// DialSession connects to the expected peer through the circuit relay path and
// runs the dialer side of the exchange protocol.
func DialSession(ctx context.Context, h host.Host, relay RelayAddr, expected peer.ID, bytesLen int) (Outcome, error) {
	circuitRaw := relay.Base.String() + "/p2p/" + relay.RelayID.String() + "/p2p-circuit/p2p/" + expected.String()
	circuit, err := ma.NewMultiaddr(circuitRaw)
	if err != nil {
		return Outcome{}, errors.New("build circuit address failed")
	}
	if err := h.Connect(ctx, peer.AddrInfo{ID: expected, Addrs: []ma.Multiaddr{circuit}}); err != nil {
		return Outcome{}, errors.New("connect remote via relay failed")
	}
	conns := h.Network().ConnsToPeer(expected)
	if len(conns) != 1 {
		return Outcome{}, errors.New("unexpected relayed connection count")
	}
	info := connInfoFrom(conns[0], expected)
	transport, security, err := validateExchangeConn(info, false)
	if err != nil {
		return Outcome{}, err
	}
	streamCtx := network.WithAllowLimitedConn(ctx, "probe exchange")
	streamCtx = network.WithNoDial(streamCtx, "relay connection established")
	stream, err := h.NewStream(streamCtx, expected, ExchangeProtocol)
	if err != nil {
		return Outcome{}, errors.New("open exchange stream failed")
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	}
	stats, err := runDialExchange(stream, bytesLen)
	if err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	addrs, err := directListenAddrs(h)
	if err != nil {
		stream.Reset()
		return Outcome{}, err
	}
	_ = stream.Close()
	return Outcome{
		Path:          "/p2p-circuit",
		Limited:       true,
		Transport:     transport,
		Security:      security,
		ListenAddrs:   addrs,
		SentBytes:     stats.SentBytes,
		ReceivedBytes: stats.ReceivedBytes,
		EchoedBytes:   stats.EchoedBytes,
		Verified:      true,
	}, nil
}

func directListenAddrs(h host.Host) ([]string, error) {
	out := []string{}
	for _, addr := range h.Network().ListenAddresses() {
		if addr.String() == "/p2p-circuit" {
			continue
		}
		out = append(out, addr.String())
	}
	if len(out) > 0 {
		return out, errors.New("host has direct listen addresses")
	}
	return out, nil
}
