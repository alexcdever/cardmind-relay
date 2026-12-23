package manage

import (
	"encoding/json"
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
	session  http.Handler
}

// Option customizes the management handler.
type Option func(*Handler)

// WithSession mounts POST /session on the loopback management listener.
func WithSession(handler http.Handler) Option {
	return func(h *Handler) {
		if handler != nil {
			h.session = handler
		}
	}
}

// New returns the loopback management HTTP handler.
func New(m *metrics.Metrics, peerID string, limits config.Limits, opts ...Option) http.Handler {
	h := &Handler{registry: m, peerID: peerID, limits: limits, session: unavailableSession{}}
	for _, opt := range opts {
		opt(h)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", onlyGET(h.health))
	mux.HandleFunc("/metrics", onlyGET(h.metrics))
	mux.Handle("/session", onlyPOST(h.session))
	return mux
}

func onlyGET(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			next(w, r)
			return
		}
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
	}
}

func onlyPOST(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Allow", http.MethodPost)
		writeSessionJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	})
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, "{\"status\":\"ok\",\"peer_id\":%q}\n", h.peerID)
}

func (h *Handler) metrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = io.WriteString(w, h.registry.Render(h.limits))
}

type unavailableSession struct{}

func (unavailableSession) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeSessionJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	writeSessionJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "licensing_unavailable"})
}

func writeSessionJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
