package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	licensingTimeout          = 5 * time.Second
	maxLicensingResponseBytes = 64 << 10
)

var errLicensingUnavailable = errors.New("licensing service unavailable")

// LicenseResult is the licensing-service verdict.
type LicenseResult struct {
	Valid  bool
	Reason string
}

// LicenseVerifier verifies a license and device binding.
type LicenseVerifier interface {
	Verify(ctx context.Context, license, deviceID string) (LicenseResult, error)
}

// LicensingClient calls POST /projects/{project}/verify_license.
type LicensingClient struct {
	baseURL   *url.URL
	projectID string
	verifyKey string
	client    *http.Client
}

// NewLicensingClient builds a client for the validated session configuration.
func NewLicensingClient(cfg Config) *LicensingClient {
	return &LicensingClient{
		baseURL:   cfg.LicenseURL,
		projectID: cfg.ProjectID,
		verifyKey: cfg.VerifyKey,
		client: &http.Client{
			Timeout: licensingTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Verify calls the licensing service. Any transport, non-200 or malformed
// response is treated as unavailable, never as a valid license.
func (c *LicensingClient) Verify(ctx context.Context, license, deviceID string) (LicenseResult, error) {
	if c == nil || c.baseURL == nil {
		return LicenseResult{}, errLicensingUnavailable
	}
	body, err := json.Marshal(struct {
		License  string `json:"license"`
		DeviceID string `json:"device_id"`
	}{License: license, DeviceID: deviceID})
	if err != nil {
		return LicenseResult{}, errLicensingUnavailable
	}
	endpoint := *c.baseURL
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/projects/" + url.PathEscape(c.projectID) + "/verify_license"
	endpoint.RawPath = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return LicenseResult{}, errLicensingUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.verifyKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return LicenseResult{}, fmt.Errorf("%w: %v", errLicensingUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxLicensingResponseBytes))
		return LicenseResult{}, errLicensingUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxLicensingResponseBytes+1))
	if err != nil || len(raw) > maxLicensingResponseBytes {
		return LicenseResult{}, errLicensingUnavailable
	}
	var payload struct {
		Valid  bool   `json:"valid"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return LicenseResult{}, errLicensingUnavailable
	}
	return LicenseResult{Valid: payload.Valid, Reason: payload.Reason}, nil
}
