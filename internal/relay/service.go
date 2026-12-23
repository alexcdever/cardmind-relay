package relay

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/alexcdever/cardmind-relay/internal/manage"
	"github.com/alexcdever/cardmind-relay/internal/metrics"
	"github.com/alexcdever/cardmind-relay/internal/session"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	relayv2 "github.com/libp2p/go-libp2p/p2p/protocol/circuitv2/relay"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
	ma "github.com/multiformats/go-multiaddr"
)

const (
	closeTimeout                = 3 * time.Second
	managementReadHeaderTimeout = 5 * time.Second
)

// Service is the running relay with its loopback management endpoint.
type Service struct {
	cfg          config.Config
	id           identity.Identity
	metrics      *metrics.Metrics
	host         host.Host
	relay        *relayv2.Relay
	httpServer   *http.Server
	httpListener net.Listener
	sessionCfg   *session.Config
	sessionSvc   *session.Service
	grants       *Grants
}

// New prepares a relay service for the validated configuration and identity.
func New(cfg config.Config, id identity.Identity, opts ...Option) *Service {
	s := &Service{cfg: cfg, id: id, metrics: metrics.New()}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Option customizes a relay service.
type Option func(*Service)

// WithSessionConfig enables license session gating with validated settings.
func WithSessionConfig(cfg session.Config) Option {
	return func(s *Service) {
		cfgCopy := cfg
		s.sessionCfg = &cfgCopy
	}
}

func (s *Service) Start() error {
	if s.sessionCfg != nil {
		svc, err := session.New(*s.sessionCfg)
		if err != nil {
			return fmt.Errorf("start session gating: %w", err)
		}
		s.sessionSvc = svc
		if svc.Enabled() {
			s.grants = NewGrants()
		}
	}
	rm, err := buildResourceManager(s.cfg.Limits)
	if err != nil {
		return fmt.Errorf("start resource manager: %w", err)
	}
	h, err := libp2p.New(
		libp2p.Identity(s.id.Key),
		libp2p.ListenAddrs(s.cfg.Listen),
		libp2p.AddrsFactory(s.advertisedAddrs),
		libp2p.Transport(ws.New),
		libp2p.Security(noise.ID, noise.New),
		libp2p.DisableRelay(),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
		libp2p.ResourceManager(rm),
		libp2p.ConnectionGater(newOutboundBlockingGater()),
	)
	if err != nil {
		_ = rm.Close()
		return fmt.Errorf("start libp2p host: %w", err)
	}
	s.host = h
	if s.sessionSvc != nil && s.sessionSvc.Enabled() {
		s.host.SetStreamHandler(session.AuthProtocolID, s.handleAuthStream)
	}
	r, err := relayv2.New(newDirectionalHost(h, s.metrics), s.relayOptions()...)
	if err != nil {
		_ = s.host.Close()
		s.host = nil
		return fmt.Errorf("start relay service: %w", err)
	}
	s.relay = r
	ln, err := net.Listen("tcp", s.cfg.ManagementAddr)
	if err != nil {
		_ = s.relay.Close()
		_ = s.host.Close()
		s.host = nil
		s.relay = nil
		return fmt.Errorf("listen management: %w", err)
	}
	s.httpListener = ln
	managementOpts := []manage.Option{}
	if s.sessionSvc != nil {
		managementOpts = append(managementOpts, manage.WithSession(s.sessionSvc.Handler()))
	}
	s.httpServer = &http.Server{
		Handler:           manage.New(s.metrics, s.id.ID.String(), s.cfg.Limits, managementOpts...),
		ReadHeaderTimeout: managementReadHeaderTimeout,
	}
	go func() { _ = s.httpServer.Serve(ln) }()
	return nil
}

func (s *Service) Close() error {
	if s.httpServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		defer cancel()
		_ = s.httpServer.Shutdown(ctx)
		_ = s.httpServer.Close()
		s.httpServer = nil
	}
	if s.relay != nil {
		_ = s.relay.Close()
		s.relay = nil
	}
	if s.host == nil {
		return nil
	}
	err := s.host.Close()
	s.host = nil
	return err
}

func (s *Service) Metrics() *metrics.Metrics {
	return s.metrics
}

func (s *Service) advertisedAddrs(_ []ma.Multiaddr) []ma.Multiaddr {
	return []ma.Multiaddr{s.cfg.Announce}
}

func (s *Service) allowReservationAddr(addr ma.Multiaddr) bool {
	return bytes.HasPrefix(addr.Bytes(), s.cfg.Announce.Bytes())
}

func (s *Service) relayOptions() []relayv2.Option {
	acl := NewACLWithGrants(s.cfg.AllowedPeers, s.grants)
	return []relayv2.Option{
		relayv2.WithResources(s.relayResources()),
		relayv2.WithACL(acl),
		relayv2.WithReservationAddressFilter(s.allowReservationAddr),
		relayv2.WithMetricsTracer(NewTracer(s.metrics)),
	}
}

func (s *Service) relayResources() relayv2.Resources {
	res := relayv2.DefaultResources()
	res.ReservationTTL = s.cfg.Limits.ReservationTTL
	res.MaxReservations = s.cfg.Limits.MaxReservations
	res.MaxReservationsPerPeer = s.cfg.Limits.MaxReservationsPerPeer
	res.MaxReservationsPerIP = s.cfg.Limits.MaxReservationsPerIP
	res.MaxReservationsPerASN = s.cfg.Limits.MaxReservationsPerIP
	res.MaxCircuits = s.cfg.Limits.MaxCircuitsPerPeer
	res.BufferSize = s.cfg.Limits.BufferSize
	res.Limit = &relayv2.RelayLimit{
		Duration: s.cfg.Limits.CircuitDuration,
		Data:     s.cfg.Limits.CircuitBytes,
	}
	return res
}
