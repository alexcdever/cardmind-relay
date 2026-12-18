package probe

import (
	"crypto/tls"
	"crypto/x509"
	"errors"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
	ma "github.com/multiformats/go-multiaddr"
)

// NewHost builds a probe host with only WebSocket+Noise, no direct listen
// addresses, the explicit relay gater, and verified TLS roots.
func NewHost(id identity.Identity, relay RelayAddr, expected peer.ID, caPool *x509.CertPool) (host.Host, error) {
	if id.Key == nil || id.ID == "" {
		return nil, errors.New("identity missing")
	}
	tlsConfig := &tls.Config{RootCAs: caPool}
	return libp2p.New(
		libp2p.Identity(id.Key),
		libp2p.NoListenAddrs,
		libp2p.AddrsFactory(func([]ma.Multiaddr) []ma.Multiaddr { return nil }),
		libp2p.Transport(ws.New, ws.WithTLSClientConfig(tlsConfig)),
		libp2p.Security(noise.ID, noise.New),
		libp2p.EnableRelay(),
		libp2p.ConnectionGater(NewProbeGater(relay, expected)),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
}
