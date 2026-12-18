package manage

import (
	"fmt"
	"io"
	"net/http"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/metrics"
)

// Handler serves the loopback management endpoints.
type Handler struct {
	registry *metrics.Metrics
	peerID   string
	limits   config.Limits
}

// New returns the loopback management HTTP handler.
func New(m *metrics.Metrics, peerID string, limits config.Limits) http.Handler {
	h := &Handler{registry: m, peerID: peerID, limits: limits}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.health)
	mux.HandleFunc("GET /metrics", h.metrics)
	return mux
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, "{\"status\":\"ok\",\"peer_id\":%q}\n", h.peerID)
}

func (h *Handler) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = io.WriteString(w, h.registry.Render(h.limits))
}
