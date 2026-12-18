package manage

import (
	"net/http"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/metrics"
)

// New returns the loopback management HTTP handler.
func New(m *metrics.Metrics, peerID string, limits config.Limits) http.Handler {
	_ = m
	_ = peerID
	_ = limits
	return http.NotFoundHandler()
}
