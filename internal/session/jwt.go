package session

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/libp2p/go-libp2p/core/peer"
)

const (
	maxTokenBytes = 16 << 10
	tokenHeader   = `{"alg":"HS256","typ":"JWT"}`
	jtiBytes      = 16
)

var (
	// ErrExpired reports a correctly signed token past its exp claim.
	ErrExpired      = errors.New("session token expired")
	errInvalidToken = errors.New("invalid session token")
)

// Claims are the verified session token claims.
type Claims struct {
	Subject   string
	DeviceID  string
	IssuedAt  int64
	ExpiresAt int64
	TokenID   string
}

type tokenClaims struct {
	Subject   string `json:"sub"`
	DeviceID  string `json:"device_id"`
	IssuedAt  int64  `json:"iat"`
	ExpiresAt int64  `json:"exp"`
	TokenID   string `json:"jti,omitempty"`
}

// Signer issues and verifies HS256 session tokens.
type Signer struct {
	key []byte
	now func() time.Time
}

// NewSigner creates a signer from raw key bytes.
func NewSigner(key []byte) (*Signer, error) {
	if len(key) < MinSigningKeyBytes {
		return nil, errors.New("session signing key must be at least 32 bytes")
	}
	keyCopy := append([]byte(nil), key...)
	return &Signer{key: keyCopy, now: time.Now}, nil
}

// Sign issues a token using the wall clock.
func (s *Signer) Sign(license, deviceID string) (string, time.Time, error) {
	return s.SignAt(license, deviceID, s.now())
}

// SignAt issues a token as of now and returns its expiry.
func (s *Signer) SignAt(license, deviceID string, now time.Time) (string, time.Time, error) {
	if s == nil || len(s.key) < MinSigningKeyBytes {
		return "", time.Time{}, errors.New("session signer unavailable")
	}
	if license == "" {
		return "", time.Time{}, errors.New("license is required")
	}
	if _, err := peer.Decode(deviceID); err != nil {
		return "", time.Time{}, errors.New("device id must be a peer id")
	}
	tokenID, err := newTokenID()
	if err != nil {
		return "", time.Time{}, err
	}
	expiry := now.Add(TokenTTL).Truncate(time.Second)
	claims := tokenClaims{
		Subject:   license,
		DeviceID:  deviceID,
		IssuedAt:  now.Unix(),
		ExpiresAt: expiry.Unix(),
		TokenID:   tokenID,
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, err
	}
	headerPart := base64.RawURLEncoding.EncodeToString([]byte(tokenHeader))
	payloadPart := base64.RawURLEncoding.EncodeToString(payload)
	signingInput := headerPart + "." + payloadPart
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(signingInput))
	signature := mac.Sum(nil)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), expiry, nil
}

// Verify checks a token using the wall clock.
func (s *Signer) Verify(token string) (Claims, error) {
	return s.VerifyAt(token, s.now())
}

// VerifyAt checks a token as of now.
func (s *Signer) VerifyAt(token string, now time.Time) (Claims, error) {
	if s == nil || len(s.key) < MinSigningKeyBytes {
		return Claims{}, errInvalidToken
	}
	if len(token) == 0 || len(token) > maxTokenBytes {
		return Claims{}, errInvalidToken
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return Claims{}, errInvalidToken
	}
	headerRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return Claims{}, errInvalidToken
	}
	if err := verifyHeader(headerRaw); err != nil {
		return Claims{}, err
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return Claims{}, errInvalidToken
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(signature, mac.Sum(nil)) {
		return Claims{}, errInvalidToken
	}
	payloadRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return Claims{}, errInvalidToken
	}
	claims, err := verifyClaims(payloadRaw)
	if err != nil {
		return Claims{}, err
	}
	if claims.ExpiresAt <= now.Unix() {
		return Claims{}, ErrExpired
	}
	return claims, nil
}

func verifyHeader(raw []byte) error {
	fields, err := decodeObject(raw)
	if err != nil || len(fields) != 2 {
		return errInvalidToken
	}
	alg, err := decodeString(fields["alg"])
	if err != nil || alg != "HS256" {
		return errInvalidToken
	}
	typ, err := decodeString(fields["typ"])
	if err != nil || typ != "JWT" {
		return errInvalidToken
	}
	return nil
}

func verifyClaims(raw []byte) (Claims, error) {
	fields, err := decodeObject(raw)
	if err != nil {
		return Claims{}, errInvalidToken
	}
	subject, err := requiredString(fields, "sub")
	if err != nil {
		return Claims{}, err
	}
	deviceID, err := requiredString(fields, "device_id")
	if err != nil {
		return Claims{}, err
	}
	if _, err := peer.Decode(deviceID); err != nil {
		return Claims{}, errInvalidToken
	}
	expiresAt, err := requiredInteger(fields, "exp")
	if err != nil {
		return Claims{}, err
	}
	claims := Claims{Subject: subject, DeviceID: deviceID, ExpiresAt: expiresAt}
	if rawIssued, ok := fields["iat"]; ok {
		issuedAt, err := decodeInteger(rawIssued)
		if err != nil {
			return Claims{}, errInvalidToken
		}
		claims.IssuedAt = issuedAt
	}
	if rawID, ok := fields["jti"]; ok {
		tokenID, err := decodeString(rawID)
		if err != nil {
			return Claims{}, errInvalidToken
		}
		claims.TokenID = tokenID
	}
	return claims, nil
}

func requiredString(fields map[string]json.RawMessage, key string) (string, error) {
	raw, ok := fields[key]
	if !ok {
		return "", errInvalidToken
	}
	value, err := decodeString(raw)
	if err != nil || value == "" {
		return "", errInvalidToken
	}
	return value, nil
}

func requiredInteger(fields map[string]json.RawMessage, key string) (int64, error) {
	raw, ok := fields[key]
	if !ok {
		return 0, errInvalidToken
	}
	value, err := decodeInteger(raw)
	if err != nil {
		return 0, errInvalidToken
	}
	return value, nil
}

func newTokenID() (string, error) {
	var raw [jtiBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("session token id: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
