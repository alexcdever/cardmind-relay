package manage

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alexcdever/cardmind-relay/internal/config"
	"github.com/alexcdever/cardmind-relay/internal/metrics"
)

func request(h http.Handler, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestManagementEndpoints(t *testing.T) {
	m := metrics.New()
	limits := config.DefaultLimits()
	h := New(m, "peer-public-id", limits)

	health := request(h, http.MethodGet, "/healthz")
	if health.Code != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", health.Code)
	}
	if ct := health.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("healthz content-type = %q", ct)
	}
	var body struct {
		Status string `json:"status"`
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal(health.Body.Bytes(), &body); err != nil {
		t.Fatalf("healthz body: %v", err)
	}
	if body.Status != "ok" || body.PeerID != "peer-public-id" {
		t.Fatalf("healthz body = %+v", body)
	}

	met := request(h, http.MethodGet, "/metrics")
	if met.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want 200", met.Code)
	}
	if ct := met.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Fatalf("metrics content-type = %q", ct)
	}
	if met.Body.String() != m.Render(limits) {
		t.Fatalf("metrics body mismatch: %q", met.Body.String())
	}
	if !strings.Contains(met.Body.String(), "cardmind_relay_limit_reservations 16") {
		t.Fatalf("metrics missing default limit: %q", met.Body.String())
	}

	for _, path := range []string{"/", "/metrics/", "/metrics/extra", "/healthz/extra"} {
		rec := request(h, http.MethodGet, path)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, rec.Code)
		}
	}
	if rec := request(h, http.MethodGet, "/healthz?probe=1"); rec.Code != http.StatusOK {
		t.Fatalf("GET /healthz with query status = %d, want 200", rec.Code)
	}
	for _, path := range []string{"/healthz", "/metrics"} {
		for _, method := range []string{http.MethodHead, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodPatch} {
			rec := request(h, method, path)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s %s status = %d, want 405", method, path, rec.Code)
			}
			if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
				t.Fatalf("%s %s Allow = %q, want GET", method, path, allow)
			}
		}
	}

	rec := request(h, http.MethodPost, "/session")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST /session status = %d, want 503", rec.Code)
	}
	var unavailable struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &unavailable); err != nil || unavailable.Error != "licensing_unavailable" {
		t.Fatalf("POST /session body = %q, err=%v", rec.Body.String(), err)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodPatch} {
		rec := request(h, method, "/session")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("%s /session status=%d Allow=%q", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
	if rec := request(h, http.MethodPost, "/session/"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST /session/ status = %d, want 404", rec.Code)
	}
}

func TestManagementSessionRouteUsesProvidedHandler(t *testing.T) {
	called := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Method != http.MethodPost {
			t.Fatalf("session handler method = %s", r.Method)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	h := New(metrics.New(), "peer-public-id", config.DefaultLimits(), WithSession(handler))
	if rec := request(h, http.MethodPost, "/session"); rec.Code != http.StatusOK || !called {
		t.Fatalf("POST /session status = %d called=%v", rec.Code, called)
	}
	called = false
	if rec := request(h, http.MethodGet, "/session"); rec.Code != http.StatusMethodNotAllowed || called {
		t.Fatalf("GET /session status = %d called=%v", rec.Code, called)
	}
}
