package relay

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/metrics"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/core/protocol"
)

type stubStream struct {
	network.Stream
	written     [][]byte
	deadline    time.Time
	deadlineErr error
}

func (s *stubStream) Write(p []byte) (int, error) {
	cp := append([]byte(nil), p...)
	s.written = append(s.written, cp)
	return len(p), nil
}

func (s *stubStream) SetDeadline(t time.Time) error {
	s.deadline = t
	return s.deadlineErr
}

type stubDirectionalHost struct {
	host.Host
	handlerPID protocol.ID
	handler    network.StreamHandler
	stream     network.Stream
	streamErr  error
	gotPID     peer.ID
	gotPids    []protocol.ID
}

func (h *stubDirectionalHost) SetStreamHandler(pid protocol.ID, handler network.StreamHandler) {
	h.handlerPID = pid
	h.handler = handler
}

func (h *stubDirectionalHost) NewStream(_ context.Context, p peer.ID, pids ...protocol.ID) (network.Stream, error) {
	h.gotPID = p
	h.gotPids = append([]protocol.ID(nil), pids...)
	return h.stream, h.streamErr
}

func TestDirectionalHostWrapsHandlersAndStreams(t *testing.T) {
	reg := metrics.New()
	rawHost := &stubDirectionalHost{stream: &stubStream{}}
	h := newDirectionalHost(rawHost, reg)
	if h.registry != reg || h.Host != rawHost {
		t.Fatal("newDirectionalHost did not keep host and registry")
	}
	var handled network.Stream
	h.SetStreamHandler("/hop/test", func(s network.Stream) { handled = s })
	if rawHost.handlerPID != "/hop/test" || rawHost.handler == nil {
		t.Fatalf("SetStreamHandler did not register: pid=%q", rawHost.handlerPID)
	}
	inbound := &stubStream{}
	rawHost.handler(inbound)
	hop, ok := handled.(*hopDirectionStream)
	if !ok || hop.Stream != inbound || hop.registry != reg {
		t.Fatalf("wrapped handler got %T", handled)
	}

	target := testPeer(t)
	outbound, err := h.NewStream(context.Background(), target, "/stop/test")
	if err != nil {
		t.Fatalf("NewStream: %v", err)
	}
	stop, ok := outbound.(*stopDirectionStream)
	if !ok || stop.registry != reg || rawHost.gotPID != target || len(rawHost.gotPids) != 1 || rawHost.gotPids[0] != "/stop/test" {
		t.Fatalf("NewStream wrapped %T with args pid=%s pids=%v", outbound, rawHost.gotPID, rawHost.gotPids)
	}

	rawHost.streamErr = errors.New("dial failed")
	if s, err := h.NewStream(context.Background(), target, "/stop/test"); err == nil || s != nil {
		t.Fatalf("NewStream error path = (%v, %v), want error", s, err)
	}
}

func TestHopDirectionStreamCountsOnlyAfterCopyDeadline(t *testing.T) {
	reg := metrics.New()
	raw := &stubStream{}
	s := &hopDirectionStream{Stream: raw, registry: reg}
	_, _ = s.Write([]byte("a"))
	if err := s.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	_, _ = s.Write([]byte("b"))
	values := readMetrics(t, reg)
	if values["cardmind_relay_forwarded_bytes_destination_to_source_total"] != 0 {
		t.Fatalf("hop counted before copy phase: %v", values)
	}
	deadlineErr := errors.New("deadline error")
	raw.deadlineErr = deadlineErr
	if err := s.SetDeadline(time.Now().Add(time.Second)); !errors.Is(err, deadlineErr) {
		t.Fatalf("hop SetDeadline error = %v, want deadline error", err)
	}
	raw.deadlineErr = nil
	if n, err := s.Write([]byte("hello")); err != nil || n != 5 {
		t.Fatalf("hop write = (%d, %v)", n, err)
	}
	_, _ = s.Write([]byte("xy"))
	values = readMetrics(t, reg)
	if values["cardmind_relay_forwarded_bytes_destination_to_source_total"] != 7 {
		t.Fatalf("hop destination->source = %d, want 7", values["cardmind_relay_forwarded_bytes_destination_to_source_total"])
	}
	if values["cardmind_relay_forwarded_bytes_source_to_destination_total"] != 0 || values["cardmind_relay_forwarded_bytes_total"] != 0 {
		t.Fatalf("hop counted wrong direction/total: %v", values)
	}
}

func TestStopDirectionStreamCountsOnlyAfterHandshakeReset(t *testing.T) {
	reg := metrics.New()
	raw := &stubStream{}
	s := &stopDirectionStream{Stream: raw, registry: reg}
	_, _ = s.Write([]byte("a"))
	if err := s.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	_, _ = s.Write([]byte("b"))
	values := readMetrics(t, reg)
	if values["cardmind_relay_forwarded_bytes_source_to_destination_total"] != 0 {
		t.Fatalf("stop counted before zero reset: %v", values)
	}
	deadlineErr := errors.New("deadline error")
	raw.deadlineErr = deadlineErr
	if err := s.SetDeadline(time.Time{}); !errors.Is(err, deadlineErr) {
		t.Fatalf("stop zero SetDeadline error = %v, want deadline error", err)
	}
	raw.deadlineErr = nil
	if err := s.SetDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Write([]byte("cdef")); err != nil || n != 4 {
		t.Fatalf("stop write = (%d, %v)", n, err)
	}
	values = readMetrics(t, reg)
	if values["cardmind_relay_forwarded_bytes_source_to_destination_total"] != 4 {
		t.Fatalf("stop source->destination = %d, want 4", values["cardmind_relay_forwarded_bytes_source_to_destination_total"])
	}
	if values["cardmind_relay_forwarded_bytes_destination_to_source_total"] != 0 || values["cardmind_relay_forwarded_bytes_total"] != 0 {
		t.Fatalf("stop counted wrong direction/total: %v", values)
	}
}
