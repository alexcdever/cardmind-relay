package relay

import (
	"errors"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/alexcdever/cardmind-relay/internal/metrics"
)

var errNotImplemented = errors.New("not implemented")

// Service is the running relay with its loopback management endpoint.
type Service struct {
	cfg     config.Config
	id      identity.Identity
	metrics *metrics.Metrics
}

// New prepares a relay service for the validated configuration and identity.
func New(cfg config.Config, id identity.Identity) *Service {
	return &Service{cfg: cfg, id: id, metrics: metrics.New()}
}

func (s *Service) Start() error {
	return errNotImplemented
}

func (s *Service) Metrics() *metrics.Metrics {
	return s.metrics
}

func (s *Service) Close() error {
	return errNotImplemented
}
