package session

import (
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultLicenseURL is the loopback licensing-service address.
	DefaultLicenseURL = "http://127.0.0.1:8930"
	// DefaultProjectID is the licensing project used when none is configured.
	DefaultProjectID = "cardmind"
	// TokenTTL is the lifetime of every issued session token.
	TokenTTL = 24 * time.Hour
	// MinSigningKeyBytes is the minimum raw signing key size.
	MinSigningKeyBytes = 32
	// AuthProtocolID binds an issued token to the verified libp2p peer.
	AuthProtocolID = "/cardmind/relay-auth/1.0.0"
)

const (
	envLicenseVerifyKey = "RELAY_LICENSE_VERIFY_KEY"
	envLicenseURL       = "RELAY_LICENSE_URL"
	envSigningKey       = "RELAY_SESSION_SIGNING_KEY"
	envProjectID        = "RELAY_PROJECT_ID"
)

var projectIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Config is the validated session gating configuration.
type Config struct {
	Enabled    bool
	LicenseURL *url.URL
	ProjectID  string
	VerifyKey  string
	SigningKey []byte
}

// LoadConfig parses and validates the RELAY_* session environment.
//
// Both required secrets missing disables session gating. Exactly one missing,
// a short signing key, or an invalid URL/project is a startup error.
func LoadConfig(lookup func(string) string) (Config, error) {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	licenseURL, err := parseLicenseURL(lookup(envLicenseURL))
	if err != nil {
		return Config{}, err
	}
	projectID := strings.TrimSpace(lookup(envProjectID))
	if projectID == "" {
		projectID = DefaultProjectID
	}
	if !projectIDPattern.MatchString(projectID) {
		return Config{}, errors.New("invalid licensing project id")
	}

	verifyKey := lookup(envLicenseVerifyKey)
	signingKey := []byte(lookup(envSigningKey))
	cfg := Config{
		LicenseURL: licenseURL,
		ProjectID:  projectID,
		VerifyKey:  verifyKey,
		SigningKey: signingKey,
	}
	switch {
	case verifyKey == "" && len(signingKey) == 0:
		return cfg, nil
	case verifyKey == "" || len(signingKey) == 0:
		return Config{}, errors.New("incomplete session gating environment: verify key and signing key must be set together")
	case len(signingKey) < MinSigningKeyBytes:
		return Config{}, errors.New("session signing key must be at least 32 bytes")
	default:
		cfg.Enabled = true
		return cfg, nil
	}
}

func parseLicenseURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = DefaultLicenseURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, errors.New("licensing URL must be an absolute http(s) URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("licensing URL must use http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("licensing URL must not contain credentials, query or fragment")
	}
	if u.Path != "" {
		cleaned := path.Clean("/" + u.Path)
		if cleaned == "/" {
			u.Path = ""
		} else {
			u.Path = cleaned
		}
	}
	u.RawPath = ""
	return u, nil
}
