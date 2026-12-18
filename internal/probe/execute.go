package probe

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	ma "github.com/multiformats/go-multiaddr"
)

// Execute runs the validated listener or dialer endpoint.
func Execute(ctx context.Context, cfg EndpointConfig, stdout, stderr io.Writer) int {
	h, err := NewHost(cfg.ID, cfg.Relay, cfg.PeerID, cfg.CAPool)
	if err != nil {
		fmt.Fprintln(stderr, cfg.Role+": start host:", err)
		return 1
	}
	defer func() { _ = h.Close() }()
	relayInfo := peer.AddrInfo{ID: cfg.Relay.RelayID, Addrs: []ma.Multiaddr{cfg.Relay.Base}}
	if err := h.Connect(ctx, relayInfo); err != nil {
		fmt.Fprintln(stderr, cfg.Role+": connect relay:", err)
		return 1
	}
	if cfg.Role == "listen" {
		return runListenEndpoint(ctx, stdout, stderr, h, cfg)
	}
	return runDialEndpoint(ctx, stdout, stderr, h, cfg)
}

func runDialEndpoint(ctx context.Context, stdout, stderr io.Writer, h host.Host, cfg EndpointConfig) int {
	outcome, err := DialSession(ctx, h, cfg.Relay, cfg.PeerID, cfg.Bytes)
	if err != nil {
		fmt.Fprintln(stderr, "dial: exchange:", err)
		return 1
	}
	return emitResult(stdout, stderr, cfg, outcome)
}

func runListenEndpoint(ctx context.Context, stdout, stderr io.Writer, h host.Host, cfg EndpointConfig) int {
	streams, relayLost, err := prepareListener(ctx, h, cfg.Relay.RelayID)
	if err != nil {
		fmt.Fprintln(stderr, "listen:", err)
		return 1
	}
	info, err := Reserve(ctx, h, cfg.Relay, cfg.ID.ID)
	if err != nil {
		fmt.Fprintln(stderr, "listen: reserve:", err)
		return 1
	}
	if err := writeReadyEvent(stdout, cfg, info); err != nil {
		fmt.Fprintln(stderr, "listen: write ready:", err)
		return 1
	}
	stream, err := waitListenerStream(ctx, streams, relayLost)
	if err != nil {
		fmt.Fprintln(stderr, "listen:", err)
		return 1
	}
	outcome, err := ListenSession(ctx, h, stream, cfg.PeerID)
	if err != nil {
		fmt.Fprintln(stderr, "listen: exchange:", err)
		return 1
	}
	return emitResult(stdout, stderr, cfg, outcome)
}

func prepareListener(ctx context.Context, h host.Host, relayID peer.ID) (chan network.Stream, <-chan struct{}, error) {
	streams := make(chan network.Stream, 4)
	h.SetStreamHandler(ExchangeProtocol, func(s network.Stream) {
		select {
		case streams <- s:
		default:
			_ = s.Reset()
		}
	})
	relayLost, err := WatchRelayDisconnect(ctx, h, relayID)
	if err != nil {
		return nil, nil, err
	}
	return streams, relayLost, nil
}

func waitListenerStream(ctx context.Context, streams <-chan network.Stream, relayLost <-chan struct{}) (network.Stream, error) {
	select {
	case stream := <-streams:
		return stream, nil
	case <-relayLost:
		return nil, fmt.Errorf("relay disconnected")
	case <-ctx.Done():
		return nil, fmt.Errorf("timed out waiting for dial")
	}
}

func writeReadyEvent(stdout io.Writer, cfg EndpointConfig, info ReservationInfo) error {
	ready := ReadyEvent{
		Event:                "ready",
		Role:                 "listen",
		Peer:                 cfg.ID.ID.String(),
		Relay:                cfg.Relay.RelayID.String(),
		AnnounceAddrs:        info.AnnounceAddrs,
		VoucherVerified:      true,
		LimitBytes:           info.LimitData,
		LimitDurationSeconds: uint64(info.LimitDuration / time.Second),
	}
	return WriteJSONLine(stdout, ready)
}

func emitResult(stdout, stderr io.Writer, cfg EndpointConfig, outcome Outcome) int {
	result := ResultEvent{
		Event:              "result",
		Role:               cfg.Role,
		Peer:               cfg.ID.ID.String(),
		RemotePeer:         cfg.PeerID.String(),
		Relay:              cfg.Relay.RelayID.String(),
		Path:               outcome.Path,
		Limited:            outcome.Limited,
		Transport:          outcome.Transport,
		Security:           outcome.Security,
		ConnStateTransport: outcome.ConnStateTransport,
		ConnStateSecurity:  outcome.ConnStateSecurity,
		ListenAddrs:        outcome.ListenAddrs,
		SentBytes:          outcome.SentBytes,
		ReceivedBytes:      outcome.ReceivedBytes,
		EchoedBytes:        outcome.EchoedBytes,
		Verified:           outcome.Verified,
	}
	if err := WriteJSONLine(stdout, result); err != nil {
		fmt.Fprintln(stderr, cfg.Role+": write result:", err)
		return 1
	}
	fmt.Fprintf(stderr, "%s: path=%s limited=%t verified=%t\n", cfg.Role, outcome.Path, outcome.Limited, outcome.Verified)
	return 0
}
