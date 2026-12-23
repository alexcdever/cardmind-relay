package session

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := parseLicenseURL(raw)
	if err != nil {
		t.Fatalf("parse URL %q: %v", raw, err)
	}
	return u
}

type sessionResponse struct {
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	Error     string `json:"error"`
	Reason    string `json:"reason"`
}

func requestSession(t *testing.T, handler http.Handler, method, body string) (*httptest.ResponseRecorder, sessionResponse) {
	t.Helper()
	req := httptest.NewRequest(method, "/session", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var payload sessionResponse
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &payload)
	}
	return rec, payload
}

func TestSessionHandlerIssuesAndRenewsTokens(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body struct {
			License  string `json:"license"`
			DeviceID string `json:"device_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.License == "revoked" {
			_, _ = w.Write([]byte(`{"valid":false,"reason":"revoked"}`))
			return
		}
		_, _ = w.Write([]byte(`{"valid":true}`))
	}))
	defer server.Close()
	cfg, err := LoadConfig(envMap(map[string]string{
		envLicenseURL:       server.URL,
		envLicenseVerifyKey: "verify",
		envSigningKey:       strings.Repeat("s", MinSigningKeyBytes),
	}))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	device := testPeerID(t).String()
	first, firstBody := requestSession(t, svc.Handler(), http.MethodPost, `{"license":"license-A","device_id":"`+device+`"}`)
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d body=%q", first.Code, first.Body.String())
	}
	claims, err := svc.VerifyToken(firstBody.Token)
	if err != nil {
		t.Fatalf("verify issued token: %v", err)
	}
	if claims.Subject != "license-A" || claims.DeviceID != device || claims.ExpiresAt != firstBody.ExpiresAt {
		t.Fatalf("claims=%+v expires_at=%d", claims, firstBody.ExpiresAt)
	}
	if delta := time.Until(time.Unix(claims.ExpiresAt, 0)); delta < 23*time.Hour || delta > 25*time.Hour {
		t.Fatalf("token lifetime = %v", delta)
	}
	second, secondBody := requestSession(t, svc.Handler(), http.MethodPost, `{"license":"license-A","device_id":"`+device+`"}`)
	if second.Code != http.StatusOK || secondBody.Token == "" {
		t.Fatalf("second status = %d body=%q", second.Code, second.Body.String())
	}
	if firstBody.Token == secondBody.Token {
		t.Fatal("renewal returned the same token")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("licensing calls = %d, want 2", got)
	}
}

func TestSessionHandlerInvalidLicenseReasons(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			License string `json:"license"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reason := body.License
		_, _ = w.Write([]byte(`{"valid":false,"reason":"` + reason + `"}`))
	}))
	defer server.Close()
	cfg := Config{Enabled: true, LicenseURL: mustURL(t, server.URL), ProjectID: DefaultProjectID, VerifyKey: "verify", SigningKey: []byte(strings.Repeat("s", MinSigningKeyBytes))}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	device := testPeerID(t).String()
	for _, reason := range []string{"revoked", "expired", "not_found", "device_limit", "invalid"} {
		t.Run(reason, func(t *testing.T) {
			rec, body := requestSession(t, svc.Handler(), http.MethodPost, `{"license":"`+reason+`","device_id":"`+device+`"}`)
			if rec.Code != http.StatusUnauthorized || body.Error != "invalid_license" || body.Reason != reason {
				t.Fatalf("status=%d body=%+v", rec.Code, body)
			}
		})
	}
	rec, body := requestSession(t, svc.Handler(), http.MethodPost, `{"license":"unbounded long reason","device_id":"`+device+`"}`)
	if rec.Code != http.StatusUnauthorized || body.Reason != "invalid" {
		t.Fatalf("unknown reason mapping status=%d body=%+v", rec.Code, body)
	}
}

func TestSessionHandlerBadRequestsDoNotCallLicensing(t *testing.T) {
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"valid":true}`))
	}))
	defer server.Close()
	cfg := Config{Enabled: true, LicenseURL: mustURL(t, server.URL), ProjectID: DefaultProjectID, VerifyKey: "verify", SigningKey: []byte(strings.Repeat("s", MinSigningKeyBytes))}
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	device := testPeerID(t).String()
	bodies := []string{
		``,
		`{}`,
		`{"license":"license-A"}`,
		`{"device_id":"` + device + `"}`,
		`{"license":"","device_id":"` + device + `"}`,
		`{"license":"license-A","device_id":"not-a-peer"}`,
		`{"license":"license-A","device_id":"` + device + `","extra":true}`,
		`{"license":"license-A","license":"license-B","device_id":"` + device + `"}`,
		`{"license":"license-A","device_id":"` + device + `"} trailing`,
		`{"license":"` + strings.Repeat("x", maxRequestBodyBytes) + `","device_id":"` + device + `"}`,
	}
	for _, body := range bodies {
		rec, payload := requestSession(t, svc.Handler(), http.MethodPost, body)
		if rec.Code != http.StatusBadRequest || payload.Error != "invalid_request" {
			t.Fatalf("body %.80q status=%d payload=%+v", body, rec.Code, payload)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("licensing called %d times for rejected requests", calls.Load())
	}
}

func TestSessionHandlerUnavailableAndDisabled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()
	enabled, err := New(Config{Enabled: true, LicenseURL: mustURL(t, server.URL), ProjectID: DefaultProjectID, VerifyKey: "verify", SigningKey: []byte(strings.Repeat("s", MinSigningKeyBytes))})
	if err != nil {
		t.Fatal(err)
	}
	device := testPeerID(t).String()
	rec, body := requestSession(t, enabled.Handler(), http.MethodPost, `{"license":"license-A","device_id":"`+device+`"}`)
	if rec.Code != http.StatusServiceUnavailable || body.Error != "licensing_unavailable" {
		t.Fatalf("unavailable status=%d body=%+v", rec.Code, body)
	}

	disabled, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	rec, body = requestSession(t, disabled.Handler(), http.MethodPost, `{"license":"license-A","device_id":"`+device+`"}`)
	if rec.Code != http.StatusServiceUnavailable || body.Error != "licensing_unavailable" {
		t.Fatalf("disabled status=%d body=%+v", rec.Code, body)
	}
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodPatch} {
		rec, _ = requestSession(t, disabled.Handler(), method, "")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("%s status=%d Allow=%q", method, rec.Code, rec.Header().Get("Allow"))
		}
	}
}
