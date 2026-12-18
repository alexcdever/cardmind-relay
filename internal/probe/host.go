package probe

import (
	"crypto/tls"
	"crypto/x509"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
)

// NewHost builds a probe host with only WebSocket+Noise, no listen addresses,
// and the explicit CA pool for TLS verification (system roots when nil).
func NewHost(id identity.Identity, caPool *x509.CertPool) (host.Host, error) {
	tlsConfig := &tls.Config{RootCAs: caPool}
	return libp2p.New(
		libp2p.Identity(id.Key),
		libp2p.NoListenAddrs,
		libp2p.Transport(ws.New, ws.WithTLSClientConfig(tlsConfig)),
		libp2p.Security(noise.ID, noise.New),
		libp2p.EnableRelay(),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
}
