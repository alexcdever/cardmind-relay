package relay

import (
	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/libp2p/go-libp2p/core/network"
	rcmgr "github.com/libp2p/go-libp2p/p2p/host/resource-manager"
	relayv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
)

func resourceLimitsFor(limits config.Limits) rcmgr.ResourceLimits {
	return rcmgr.ResourceLimits{
		Streams:         rcmgr.LimitVal(limits.MaxStreams),
		StreamsInbound:  rcmgr.LimitVal(limits.MaxStreams),
		StreamsOutbound: rcmgr.LimitVal(limits.MaxStreams),
		Conns:           rcmgr.LimitVal(limits.MaxConnections),
		ConnsInbound:    rcmgr.LimitVal(limits.MaxConnections),
		ConnsOutbound:   rcmgr.LimitVal(limits.MaxConnections),
		Memory:          rcmgr.LimitVal64(limits.MaxMemoryBytes),
	}
}

func buildResourceManager(limits config.Limits) (network.ResourceManager, error) {
	rl := resourceLimitsFor(limits)
	partial := rcmgr.PartialLimitConfig{
		System:             rl,
		Transient:          rl,
		ServiceDefault:     rl,
		ServicePeerDefault: rl,
		PeerDefault:        rl,
		Service: map[string]rcmgr.ResourceLimits{
			relayv2.ServiceName: rl,
		},
	}
	concrete := partial.Build(rcmgr.DefaultLimits.AutoScale())
	return rcmgr.NewResourceManager(rcmgr.NewFixedLimiter(concrete))
}
