package probe

import (
	"context"
	"errors"

	"github.com/libp2p/go-libp2p/core/event"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
)

// WatchRelayDisconnect reports once when the host observes the relay peer
// becoming disconnected.
func WatchRelayDisconnect(ctx context.Context, h host.Host, relay peer.ID) (<-chan struct{}, error) {
	sub, err := h.EventBus().Subscribe(new(event.EvtPeerConnectednessChanged))
	if err != nil {
		return nil, errors.New("subscribe relay events failed")
	}
	lost := make(chan struct{}, 1)
	go func() {
		defer sub.Close()
		for {
			select {
			case raw, ok := <-sub.Out():
				if !ok {
					return
				}
				evt, ok := raw.(event.EvtPeerConnectednessChanged)
				if !ok {
					continue
				}
				if evt.Peer == relay && evt.Connectedness == network.NotConnected {
					select {
					case lost <- struct{}{}:
					default:
					}
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	return lost, nil
}
