package session

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

func testPeerID(t *testing.T) peer.ID {
	t.Helper()
	priv, _, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func testSigner(t *testing.T) *Signer {
	t.Helper()
	signer, err := NewSigner([]byte(strings.Repeat("k", MinSigningKeyBytes)))
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func TestSignAndVerifyClaims(t *testing.T) {
	signer := testSigner(t)
	device := testPeerID(t).String()
	now := time.Unix(1_800_000_000, 0)
	token, expiry, err := signer.SignAt("license-value", device, now)
	if err != nil {
		t.Fatalf("SignAt: %v", err)
	}
	if want := now.Add(TokenTTL); !expiry.Equal(want) {
		t.Fatalf("expiry = %v, want %v", expiry, want)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts", len(parts))
	}
	header, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	var headerFields map[string]string
	if err := json.Unmarshal(header, &headerFields); err != nil {
		t.Fatal(err)
	}
	if headerFields["alg"] != "HS256" || headerFields["typ"] != "JWT" {
		t.Fatalf("header = %v", headerFields)
	}
	claims, err := signer.VerifyAt(token, now.Add(time.Hour))
	if err != nil {
		t.Fatalf("VerifyAt: %v", err)
	}
	if claims.Subject != "license-value" || claims.DeviceID != device {
		t.Fatalf("claims = %+v", claims)
	}
	if claims.IssuedAt != now.Unix() || claims.ExpiresAt != expiry.Unix() {
		t.Fatalf("claim times = iat %d exp %d", claims.IssuedAt, claims.ExpiresAt)
	}
	if claims.TokenID == "" {
		t.Fatal("token id is empty")
	}
}

func TestSignAtProducesDistinctTokensWithinOneSecond(t *testing.T) {
	signer := testSigner(t)
	device := testPeerID(t).String()
	now := time.Unix(1_800_000_000, 500_000_000)
	first, _, err := signer.SignAt("license", device, now)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := signer.SignAt("license", device, now)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two issuances in the same second produced the same token")
	}
}

func TestVerifyRejectsMalformedAndExpiredTokens(t *testing.T) {
	signer := testSigner(t)
	device := testPeerID(t).String()
	now := time.Unix(1_800_000_000, 0)
	valid, _, err := signer.SignAt("license", device, now)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(valid, ".")
	tampered := tamperSignature(valid)
	noneToken := rawToken(t, signer.key, `{"alg":"none","typ":"JWT"}`, `{"sub":"license","device_id":"`+device+`","iat":1800000000,"exp":1800086400}`)
	wrongAlg := rawToken(t, signer.key, `{"alg":"HS512","typ":"JWT"}`, `{"sub":"license","device_id":"`+device+`","iat":1800000000,"exp":1800086400}`)
	missingSub := rawToken(t, signer.key, tokenHeader, `{"device_id":"`+device+`","iat":1800000000,"exp":1800086400}`)
	missingDevice := rawToken(t, signer.key, tokenHeader, `{"sub":"license","iat":1800000000,"exp":1800086400}`)
	missingExp := rawToken(t, signer.key, tokenHeader, `{"sub":"license","device_id":"`+device+`","iat":1800000000}`)
	invalidDevice := rawToken(t, signer.key, tokenHeader, `{"sub":"license","device_id":"not-a-peer","iat":1800000000,"exp":1800086400}`)
	duplicateClaim := rawToken(t, signer.key, tokenHeader, `{"sub":"license","sub":"other","device_id":"`+device+`","iat":1800000000,"exp":1800086400}`)
	cases := map[string]string{
		"empty":           "",
		"missing parts":   parts[0] + "." + parts[1],
		"bad base64":      "!!!." + parts[1] + "." + parts[2],
		"tampered":        tampered,
		"alg none":        noneToken,
		"alg HS512":       wrongAlg,
		"missing sub":     missingSub,
		"missing device":  missingDevice,
		"missing exp":     missingExp,
		"invalid device":  invalidDevice,
		"duplicate claim": duplicateClaim,
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := signer.VerifyAt(token, now); err == nil {
				t.Fatal("VerifyAt accepted invalid token")
			}
		})
	}
	if _, err := signer.VerifyAt(valid, now.Add(TokenTTL)); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired token error = %v, want ErrExpired", err)
	}
}

func tamperSignature(token string) string {
	parts := strings.Split(token, ".")
	signature := []byte(parts[2])
	if signature[0] == 'A' {
		signature[0] = 'B'
	} else {
		signature[0] = 'A'
	}
	return parts[0] + "." + parts[1] + "." + string(signature)
}

func rawToken(t *testing.T, key []byte, header, claims string) string {
	t.Helper()
	headerPart := base64.RawURLEncoding.EncodeToString([]byte(header))
	claimsPart := base64.RawURLEncoding.EncodeToString([]byte(claims))
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(headerPart + "." + claimsPart))
	return headerPart + "." + claimsPart + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestDecodeStrictObjectRejectsDuplicatesAndTrailingData(t *testing.T) {
	for _, body := range []string{
		`{"a":1,"a":2}`,
		`{"a":1} {"b":2}`,
		`{"a":1} trailing`,
		`[1,2]`,
		``,
	} {
		if _, err := DecodeStrictObject([]byte(body)); err == nil {
			t.Fatalf("DecodeStrictObject accepted %q", body)
		}
	}
	if _, err := DecodeStrictObject([]byte(`{"token":"x"}`)); err != nil {
		t.Fatalf("DecodeStrictObject rejected valid object: %v", err)
	}
}

func TestNewSignerCopiesKey(t *testing.T) {
	key := bytes.Repeat([]byte("k"), MinSigningKeyBytes)
	signer, err := NewSigner(key)
	if err != nil {
		t.Fatal(err)
	}
	key[0] = 'x'
	device := testPeerID(t).String()
	token, _, err := signer.SignAt("license", device, time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signer.VerifyAt(token, time.Unix(1_800_000_001, 0)); err != nil {
		t.Fatalf("signer kept caller key alias: %v", err)
	}
}
