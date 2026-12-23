package session

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLicensingClientVerify(t *testing.T) {
	var gotPath, gotAuth, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var body struct {
			License  string `json:"license"`
			DeviceID string `json:"device_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotBody = body.License + "|" + body.DeviceID
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"valid":true}`))
	}))
	defer server.Close()
	cfg, err := LoadConfig(envMap(map[string]string{
		envLicenseURL:       server.URL,
		envLicenseVerifyKey: "verify-key",
		envSigningKey:       strings.Repeat("s", MinSigningKeyBytes),
	}))
	if err != nil {
		t.Fatal(err)
	}
	result, err := NewLicensingClient(cfg).Verify(context.Background(), "license-A", "peer-A")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !result.Valid {
		t.Fatal("valid response was not accepted")
	}
	if gotPath != "/projects/cardmind/verify_license" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "Bearer verify-key" {
		t.Fatalf("authorization = %q", gotAuth)
	}
	if gotBody != "license-A|peer-A" {
		t.Fatalf("body = %q", gotBody)
	}
}

func TestLicensingClientRejectsInvalidAndUnavailable(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		body    string
		valid   bool
		reason  string
		wantErr bool
	}{
		{name: "invalid revoked", status: 200, body: `{"valid":false,"reason":"revoked"}`, reason: "revoked"},
		{name: "invalid expired", status: 200, body: `{"valid":false,"reason":"expired"}`, reason: "expired"},
		{name: "server error", status: 500, body: `{"valid":true}`, wantErr: true},
		{name: "redirect", status: 302, body: "", wantErr: true},
		{name: "malformed", status: 200, body: `{`, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			cfg := Config{
				Enabled:    true,
				LicenseURL: mustURL(t, server.URL),
				ProjectID:  DefaultProjectID,
				VerifyKey:  "verify",
				SigningKey: []byte(strings.Repeat("s", MinSigningKeyBytes)),
			}
			result, err := NewLicensingClient(cfg).Verify(context.Background(), "license", "peer")
			if tc.wantErr {
				if err == nil {
					t.Fatal("unavailable response was accepted")
				}
				return
			}
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if result.Valid != tc.valid || result.Reason != tc.reason {
				t.Fatalf("result = %+v", result)
			}
		})
	}
}

func TestLicensingClientUnreachable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := server.URL
	server.Close()
	cfg := Config{Enabled: true, LicenseURL: mustURL(t, url), ProjectID: DefaultProjectID, VerifyKey: "verify"}
	if _, err := NewLicensingClient(cfg).Verify(context.Background(), "license", "peer"); err == nil {
		t.Fatal("unreachable licensing service was accepted")
	}
}
