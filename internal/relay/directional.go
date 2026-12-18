package relay

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/metrics"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

// directionalHost wraps the relay host so relayed stream writes are counted
// per direction. The hop stream receives source traffic; the stop stream
// receives traffic written toward the reserved destination.
type directionalHost struct {
	host.Host
	registry *metrics.Metrics
}

func newDirectionalHost(h host.Host, registry *metrics.Metrics) *directionalHost {
	return &directionalHost{Host: h, registry: registry}
}

func (h *directionalHost) SetStreamHandler(pid protocol.ID, handler network.StreamHandler) {
	h.Host.SetStreamHandler(pid, func(s network.Stream) {
		handler(&hopDirectionStream{Stream: s, registry: h.registry})
	})
}

func (h *directionalHost) NewStream(ctx context.Context, p peer.ID, pids ...protocol.ID) (network.Stream, error) {
	s, err := h.Host.NewStream(ctx, p, pids...)
	if err != nil {
		return nil, err
	}
	return &stopDirectionStream{Stream: s, registry: h.registry}, nil
}

// hopDirectionStream counts relay writes back toward the source peer
// (destination -> source direction) once the relay copy phase starts.
type hopDirectionStream struct {
	network.Stream
	registry *metrics.Metrics
	counting atomic.Bool
}

func (s *hopDirectionStream) SetDeadline(t time.Time) error {
	err := s.Stream.SetDeadline(t)
	if !t.IsZero() {
		s.counting.Store(true)
	}
	return err
}

func (s *hopDirectionStream) Write(p []byte) (int, error) {
	n, err := s.Stream.Write(p)
	if s.counting.Load() {
		s.registry.BytesTransferredDestinationToSource(n)
	}
	return n, err
}

// stopDirectionStream counts relay writes toward the destination peer
// (source -> destination direction) once the stop handshake has completed.
type stopDirectionStream struct {
	network.Stream
	registry *metrics.Metrics
	zeroSeen bool
	counting atomic.Bool
}

func (s *stopDirectionStream) SetDeadline(t time.Time) error {
	err := s.Stream.SetDeadline(t)
	if t.IsZero() {
		s.zeroSeen = true
		return err
	}
	if s.zeroSeen {
		s.counting.Store(true)
	}
	return err
}

func (s *stopDirectionStream) Write(p []byte) (int, error) {
	n, err := s.Stream.Write(p)
	if s.counting.Load() {
		s.registry.BytesTransferredSourceToDestination(n)
	}
	return n, err
}
