package probe

import (
	"context"
	"errors"

	"github.com/libp2p/go-libp2p/core/event"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

// WatchRelayDisconnect closes the returned channel once when the host observes
// the relay peer becoming disconnected. Cancellation, unrelated events and a
// closed subscription leave the channel open.
func WatchRelayDisconnect(ctx context.Context, h host.Host, relay peer.ID) (<-chan struct{}, error) {
	sub, err := h.EventBus().Subscribe(new(event.EvtPeerConnectednessChanged))
	if err != nil {
		return nil, errors.New("subscribe relay events failed")
	}
	lost := make(chan struct{})
	go watchRelayEvents(ctx, sub, relay, lost)
	return lost, nil
}

func watchRelayEvents(ctx context.Context, sub event.Subscription, relay peer.ID, lost chan struct{}) {
	defer sub.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case raw, ok := <-sub.Out():
			if !ok {
				return
			}
			if isRelayDisconnectEvent(raw, relay) {
				close(lost)
				return
			}
		}
	}
}

func isRelayDisconnectEvent(raw any, relay peer.ID) bool {
	evt, ok := raw.(event.EvtPeerConnectednessChanged)
	if !ok {
		return false
	}
	return evt.Peer == relay && evt.Connectedness == network.NotConnected
}
