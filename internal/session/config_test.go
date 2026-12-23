package session

import (
	"strings"
	"testing"
)

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadConfigAllMissingDisablesGating(t *testing.T) {
	cfg, err := LoadConfig(envMap(nil))
	if err != nil {
		t.Fatalf("LoadConfig(all missing) error = %v", err)
	}
	if cfg.Enabled {
		t.Fatal("all missing environment enabled session gating")
	}
	if cfg.LicenseURL == nil || cfg.LicenseURL.String() != DefaultLicenseURL {
		t.Fatalf("default URL = %v, want %s", cfg.LicenseURL, DefaultLicenseURL)
	}
	if cfg.ProjectID != DefaultProjectID {
		t.Fatalf("default project = %q, want %q", cfg.ProjectID, DefaultProjectID)
	}
}

func TestLoadConfigCompleteEnablesGating(t *testing.T) {
	key := strings.Repeat("s", MinSigningKeyBytes)
	cfg, err := LoadConfig(envMap(map[string]string{
		envLicenseVerifyKey: "verify-key",
		envSigningKey:       key,
	}))
	if err != nil {
		t.Fatalf("LoadConfig(complete) error = %v", err)
	}
	if !cfg.Enabled {
		t.Fatal("complete environment did not enable session gating")
	}
	if cfg.VerifyKey != "verify-key" || string(cfg.SigningKey) != key {
		t.Fatal("validated config did not preserve keys")
	}
}

func TestLoadConfigRejectsIncompleteOrInvalid(t *testing.T) {
	longKey := strings.Repeat("s", MinSigningKeyBytes)
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"verify key only", map[string]string{envLicenseVerifyKey: "verify"}},
		{"signing key only", map[string]string{envSigningKey: longKey}},
		{"short signing key", map[string]string{envLicenseVerifyKey: "verify", envSigningKey: strings.Repeat("s", MinSigningKeyBytes-1)}},
		{"missing scheme", map[string]string{envLicenseURL: "127.0.0.1:8930", envLicenseVerifyKey: "verify", envSigningKey: longKey}},
		{"unsupported scheme", map[string]string{envLicenseURL: "ftp://127.0.0.1:8930", envLicenseVerifyKey: "verify", envSigningKey: longKey}},
		{"credentials in url", map[string]string{envLicenseURL: "http://user@127.0.0.1:8930", envLicenseVerifyKey: "verify", envSigningKey: longKey}},
		{"query in url", map[string]string{envLicenseURL: "http://127.0.0.1:8930?x=1", envLicenseVerifyKey: "verify", envSigningKey: longKey}},
		{"invalid project", map[string]string{envProjectID: "../cardmind", envLicenseVerifyKey: "verify", envSigningKey: longKey}},
		{"empty project segment", map[string]string{envProjectID: "cardmind/other", envLicenseVerifyKey: "verify", envSigningKey: longKey}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadConfig(envMap(tc.env)); err == nil {
				t.Fatal("LoadConfig accepted invalid environment")
			}
		})
	}
}

func TestLoadConfigTrimsOptionalValues(t *testing.T) {
	key := strings.Repeat("s", MinSigningKeyBytes)
	cfg, err := LoadConfig(envMap(map[string]string{
		envLicenseURL:       "  http://127.0.0.1:8930/api/  ",
		envProjectID:        " cardmind ",
		envLicenseVerifyKey: "verify",
		envSigningKey:       key,
	}))
	if err != nil {
		t.Fatalf("LoadConfig error = %v", err)
	}
	if cfg.LicenseURL.String() != "http://127.0.0.1:8930/api" {
		t.Fatalf("URL = %q", cfg.LicenseURL.String())
	}
	if cfg.ProjectID != "cardmind" {
		t.Fatalf("project = %q", cfg.ProjectID)
	}
}
