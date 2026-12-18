package probe

import (
	"crypto/x509"
	"fmt"
	"path/filepath"
	"time"

	"github.com/alexcdever/cardmind-relay/internal/identity"
	"github.com/libp2p/go-libp2p/core/peer"
)

const (
	minTimeout = time.Second
	maxTimeout = 300 * time.Second
)

// EndpointArgs are the raw CLI flags for listen or dial.
type EndpointArgs struct {
	Role       string
	KeyPath    string
	RelayRaw   string
	PeerRaw    string
	TimeoutRaw string
	CAPath     string
	Bytes      int
}

// EndpointConfig is the validated endpoint configuration.
type EndpointConfig struct {
	Role    string
	ID      identity.Identity
	Relay   RelayAddr
	PeerID  peer.ID
	Timeout time.Duration
	Bytes   int
	CAPool  *x509.CertPool
}

// CLIError carries the exit code and user-facing message.
type CLIError struct {
	Code    int
	Message string
}

func (e *CLIError) Error() string {
	return e.Message
}

// ValidKeyPath checks that an identity path is absolute, clean and names a file.
func ValidKeyPath(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path && path != string(filepath.Separator)
}

// ValidateEndpoint validates raw endpoint flags into a probe configuration.
func ValidateEndpoint(a EndpointArgs) (EndpointConfig, *CLIError) {
	cfg, cliErr := validateBaseArgs(a)
	if cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	id, cliErr := loadIdentityArg(a)
	if cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	if cliErr := validatePeerConflict(a.Role, id.ID, cfg.Relay.RelayID, cfg.PeerID); cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	cfg.ID = id
	return cfg, nil
}

func validateBaseArgs(a EndpointArgs) (EndpointConfig, *CLIError) {
	if err := validateRequiredArgs(a); err != nil {
		return EndpointConfig{}, err
	}
	timeout, cliErr := parseTimeoutArg(a.TimeoutRaw)
	if cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	if cliErr := validateRoleBytes(a); cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	caPool, cliErr := loadOptionalCAPool(a.CAPath)
	if cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	relay, cliErr := parseRelayArg(a.RelayRaw)
	if cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	peerID, cliErr := parsePeerArg(a.PeerRaw)
	if cliErr != nil {
		return EndpointConfig{}, cliErr
	}
	return EndpointConfig{Role: a.Role, Relay: relay, PeerID: peerID, Timeout: timeout, Bytes: a.Bytes, CAPool: caPool}, nil
}

func validateRoleBytes(a EndpointArgs) *CLIError {
	if a.Role != "dial" {
		return nil
	}
	return validateBytesArg(a.Bytes)
}

func validateRequiredArgs(a EndpointArgs) *CLIError {
	if ValidKeyPath(a.KeyPath) && a.RelayRaw != "" && a.PeerRaw != "" && a.TimeoutRaw != "" {
		return nil
	}
	return &CLIError{
		Code:    2,
		Message: fmt.Sprintf("usage: relay-probe %s -key <path> -relay <wss-multiaddr> -peer <peer-id> -timeout <duration> [-ca <pem>]", a.Role),
	}
}

func parseTimeoutArg(raw string) (time.Duration, *CLIError) {
	timeout, err := time.ParseDuration(raw)
	if err != nil || timeout < minTimeout || timeout > maxTimeout {
		return 0, &CLIError{Code: 2, Message: "invalid -timeout: must be between 1s and 300s"}
	}
	return timeout, nil
}

func validateBytesArg(size int) *CLIError {
	if size < MinBytes || size > MaxBytes {
		return &CLIError{Code: 2, Message: fmt.Sprintf("invalid -bytes: must be between %d and %d", MinBytes, MaxBytes)}
	}
	return nil
}

func loadOptionalCAPool(path string) (*x509.CertPool, *CLIError) {
	if path == "" {
		return nil, nil
	}
	pool, err := LoadCAPool(path)
	if err != nil {
		return nil, &CLIError{Code: 2, Message: "invalid -ca: " + err.Error()}
	}
	return pool, nil
}

func parseRelayArg(raw string) (RelayAddr, *CLIError) {
	relay, err := ParseRelayAddr(raw)
	if err != nil {
		return RelayAddr{}, &CLIError{Code: 2, Message: "invalid -relay: " + err.Error()}
	}
	return relay, nil
}

func parsePeerArg(raw string) (peer.ID, *CLIError) {
	peerID, err := peer.Decode(raw)
	if err != nil || peerID == "" {
		return "", &CLIError{Code: 2, Message: "invalid -peer: malformed peer ID"}
	}
	return peerID, nil
}

func loadIdentityArg(a EndpointArgs) (identity.Identity, *CLIError) {
	id, err := identity.Load(a.KeyPath)
	if err != nil {
		return identity.Identity{}, &CLIError{Code: 1, Message: a.Role + ": " + err.Error()}
	}
	return id, nil
}

func validatePeerConflict(role string, localID, relayID, peerID peer.ID) *CLIError {
	if peerID == localID || relayID == localID || relayID == peerID {
		return &CLIError{Code: 2, Message: "invalid peer configuration: local, remote and relay peers must differ"}
	}
	return nil
}
