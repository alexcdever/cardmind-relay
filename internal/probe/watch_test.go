package probe

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/event"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
)

type fakeSubscription struct {
	out    chan any
	closed chan struct{}
}

func (s *fakeSubscription) Close() error {
	if s.closed != nil {
		select {
		case <-s.closed:
		default:
			close(s.closed)
		}
	}
	return nil
}
func (s *fakeSubscription) Out() <-chan any { return s.out }
func (s *fakeSubscription) Name() string    { return "fake" }
func (s *fakeSubscription) String() string  { return "fake" }

type fakeBus struct {
	sub event.Subscription
	err error
}

func (b fakeBus) Subscribe(any, ...event.SubscriptionOpt) (event.Subscription, error) {
	return b.sub, b.err
}
func (b fakeBus) Emitter(any, ...event.EmitterOpt) (event.Emitter, error) {
	return nil, errors.New("unused")
}
func (b fakeBus) GetAllEventTypes() []reflect.Type { return nil }

type fakeHost struct {
	host.Host
	bus event.Bus
}

func (h fakeHost) EventBus() event.Bus { return h.bus }

func TestWatchRelayDisconnectSubscribesAndFilters(t *testing.T) {
	relay := mustPeer(t, testPeerID(t))
	other := mustPeer(t, testPeerID(t))
	sub := &fakeSubscription{out: make(chan any, 4), closed: make(chan struct{})}
	h := fakeHost{bus: fakeBus{sub: sub}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lost, err := WatchRelayDisconnect(ctx, h, relay)
	if err != nil {
		t.Fatalf("WatchRelayDisconnect: %v", err)
	}
	sub.out <- "unexpected type"
	sub.out <- event.EvtPeerConnectednessChanged{Peer: other, Connectedness: network.NotConnected}
	sub.out <- event.EvtPeerConnectednessChanged{Peer: relay, Connectedness: network.Connected}
	select {
	case <-lost:
		t.Fatal("watch reported disconnect for unrelated event")
	case <-time.After(50 * time.Millisecond):
	}
	sub.out <- event.EvtPeerConnectednessChanged{Peer: relay, Connectedness: network.NotConnected}
	select {
	case <-lost:
	case <-time.After(time.Second):
		t.Fatal("watch did not report relay disconnect")
	}
	select {
	case <-sub.closed:
	case <-time.After(time.Second):
		t.Fatal("watch did not finish after buffering disconnect event")
	}
	close(sub.out)
}

func TestWatchRelayDisconnectClosesSignalWithoutBlocking(t *testing.T) {
	relay := mustPeer(t, testPeerID(t))
	sub := &fakeSubscription{out: make(chan any, 1), closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	lost, err := WatchRelayDisconnect(ctx, fakeHost{bus: fakeBus{sub: sub}}, relay)
	if err != nil {
		t.Fatalf("WatchRelayDisconnect: %v", err)
	}
	sub.out <- event.EvtPeerConnectednessChanged{Peer: relay, Connectedness: network.NotConnected}
	select {
	case <-sub.closed:
	case <-time.After(time.Second):
		t.Fatal("watch blocked without a signal receiver")
	}
	select {
	case _, ok := <-lost:
		if ok {
			t.Fatal("relay disconnect signal sent a value instead of closing the channel")
		}
	case <-time.After(time.Second):
		t.Fatal("relay disconnect signal did not close the channel")
	}
	select {
	case _, ok := <-lost:
		if ok {
			t.Fatal("relay disconnect signal channel reopened or held a value")
		}
	case <-time.After(time.Second):
		t.Fatal("relay disconnect signal channel is not closed")
	}
}

func TestWatchRelayDisconnectKeepsSignalOpenOnUnrelatedEventsAndCancel(t *testing.T) {
	relay := mustPeer(t, testPeerID(t))
	other := mustPeer(t, testPeerID(t))
	sub := &fakeSubscription{out: make(chan any), closed: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	lost, err := WatchRelayDisconnect(ctx, fakeHost{bus: fakeBus{sub: sub}}, relay)
	if err != nil {
		t.Fatalf("WatchRelayDisconnect: %v", err)
	}
	sub.out <- "unexpected type"
	sub.out <- event.EvtPeerConnectednessChanged{Peer: other, Connectedness: network.NotConnected}
	sub.out <- event.EvtPeerConnectednessChanged{Peer: relay, Connectedness: network.Connected}
	select {
	case _, ok := <-lost:
		t.Fatalf("unrelated event affected signal channel, ok=%v", ok)
	default:
	}
	cancel()
	select {
	case <-sub.closed:
	case <-time.After(time.Second):
		t.Fatal("subscription leaked after context cancel")
	}
	select {
	case _, ok := <-lost:
		t.Fatalf("context cancel affected signal channel, ok=%v", ok)
	default:
	}
}

func TestWatchRelayDisconnectStopsOnClosedSubOrCancel(t *testing.T) {
	relay := mustPeer(t, testPeerID(t))
	t.Run("closed channel", func(t *testing.T) {
		sub := &fakeSubscription{out: make(chan any), closed: make(chan struct{})}
		close(sub.out)
		lost, err := WatchRelayDisconnect(context.Background(), fakeHost{bus: fakeBus{sub: sub}}, relay)
		if err != nil {
			t.Fatalf("WatchRelayDisconnect closed channel: %v", err)
		}
		select {
		case <-sub.closed:
		case <-time.After(time.Second):
			t.Fatal("subscription leaked after channel close")
		}
		select {
		case _, ok := <-lost:
			t.Fatalf("closed subscription affected signal channel, ok=%v", ok)
		default:
		}
	})
	t.Run("context cancel", func(t *testing.T) {
		sub := &fakeSubscription{out: make(chan any, 1), closed: make(chan struct{})}
		ctx, cancel := context.WithCancel(context.Background())
		lost, err := WatchRelayDisconnect(ctx, fakeHost{bus: fakeBus{sub: sub}}, relay)
		if err != nil {
			t.Fatalf("WatchRelayDisconnect cancel: %v", err)
		}
		cancel()
		select {
		case <-sub.closed:
		case <-time.After(time.Second):
			t.Fatal("subscription leaked after context cancel")
		}
		sub.out <- event.EvtPeerConnectednessChanged{Peer: relay, Connectedness: network.NotConnected}
		select {
		case _, ok := <-lost:
			t.Fatalf("cancelled watch affected signal channel, ok=%v", ok)
		default:
		}
	})
	t.Run("subscribe error", func(t *testing.T) {
		h := fakeHost{bus: fakeBus{err: errors.New("boom")}}
		if _, err := WatchRelayDisconnect(context.Background(), h, relay); err == nil {
			t.Fatal("subscribe error not returned")
		}
	})
}
