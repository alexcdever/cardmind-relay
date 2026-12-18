package relay

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/alexcdever/cardmind-relay/internal/manage"
	"github.com/alexcdever/cardmind-relay/internal/metrics"
	libp2p "github.com/libp2p/go-libp2p"
	"github.com/libp2p/go-libp2p/core/host"
	"github.com/libp2p/go-libp2p/p2p/security/noise"
	ws "github.com/libp2p/go-libp2p/p2p/transport/websocket"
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
	httpServer   *http.Server
	httpListener net.Listener
}

// New prepares a relay service for the validated configuration and identity.
func New(cfg config.Config, id identity.Identity) *Service {
	return &Service{cfg: cfg, id: id, metrics: metrics.New()}
}

func (s *Service) Start() error {
	h, err := libp2p.New(
		libp2p.Identity(s.id.Key),
		libp2p.ListenAddrs(s.cfg.Listen),
		libp2p.Transport(ws.New),
		libp2p.Security(noise.ID, noise.New),
		libp2p.DisableRelay(),
		libp2p.Ping(false),
		libp2p.DisableMetrics(),
	)
	if err != nil {
		return fmt.Errorf("start libp2p host: %w", err)
	}
	s.host = h
	ln, err := net.Listen("tcp", s.cfg.ManagementAddr)
	if err != nil {
		_ = s.host.Close()
		s.host = nil
		return fmt.Errorf("listen management: %w", err)
	}
	s.httpListener = ln
	s.httpServer = &http.Server{
		Handler:           manage.New(s.metrics, s.id.ID.String(), s.cfg.Limits),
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
