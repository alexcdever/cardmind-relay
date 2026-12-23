package session

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

const maxRequestBodyBytes = 16 << 10

// Service owns session token issuance and verification.
type Service struct {
	config   Config
	signer   *Signer
	verifier LicenseVerifier
}

// New builds a session service from validated configuration.
func New(cfg Config) (*Service, error) {
	svc := &Service{config: cfg}
	if !cfg.Enabled {
		return svc, nil
	}
	signer, err := NewSigner(cfg.SigningKey)
	if err != nil {
		return nil, err
	}
	svc.signer = signer
	svc.verifier = NewLicensingClient(cfg)
	return svc, nil
}

// Enabled reports whether license gating is active.
func (s *Service) Enabled() bool {
	return s != nil && s.config.Enabled
}

// VerifyToken verifies a token as of now.
func (s *Service) VerifyToken(token string) (Claims, error) {
	if s == nil || s.signer == nil {
		return Claims{}, errInvalidToken
	}
	return s.signer.Verify(token)
}

// Sign issues a token for a verified license and device.
func (s *Service) Sign(license, deviceID string) (string, time.Time, error) {
	if s == nil || s.signer == nil {
		return "", time.Time{}, errors.New("session gating disabled")
	}
	return s.signer.Sign(license, deviceID)
}

// Handler returns the loopback /session endpoint.
func (s *Service) Handler() http.Handler {
	return s
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if s == nil || !s.config.Enabled || s.verifier == nil || s.signer == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "licensing_unavailable"})
		return
	}
	request, err := decodeSessionRequest(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	result, err := s.verifier.Verify(r.Context(), request.license, request.deviceID)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "licensing_unavailable"})
		return
	}
	if !result.Valid {
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error":  "invalid_license",
			"reason": mapLicenseReason(result.Reason),
		})
		return
	}
	token, expiry, err := s.signer.Sign(request.license, request.deviceID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_signing_failed"})
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Token     string `json:"token"`
		ExpiresAt int64  `json:"expires_at"`
	}{Token: token, ExpiresAt: expiry.Unix()})
}

type sessionRequest struct {
	license  string
	deviceID string
}

func decodeSessionRequest(r *http.Request) (sessionRequest, error) {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes+1))
	if err != nil || len(body) == 0 || len(body) > maxRequestBodyBytes {
		return sessionRequest{}, errors.New("invalid request body")
	}
	fields, err := decodeObject(body)
	if err != nil || len(fields) != 2 {
		return sessionRequest{}, errors.New("invalid request fields")
	}
	license, ok := fields["license"]
	if !ok {
		return sessionRequest{}, errors.New("missing license")
	}
	deviceID, ok := fields["device_id"]
	if !ok {
		return sessionRequest{}, errors.New("missing device id")
	}
	licenseText, err := decodeString(license)
	if err != nil || licenseText == "" {
		return sessionRequest{}, errors.New("invalid license")
	}
	deviceText, err := decodeString(deviceID)
	if err != nil {
		return sessionRequest{}, errors.New("invalid device id")
	}
	if _, err := peer.Decode(deviceText); err != nil {
		return sessionRequest{}, errors.New("invalid device id")
	}
	return sessionRequest{license: licenseText, deviceID: deviceText}, nil
}

func mapLicenseReason(reason string) string {
	switch reason {
	case "revoked", "expired", "not_found", "invalid", "device_limit":
		return reason
	default:
		return "invalid"
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
