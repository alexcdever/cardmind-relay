package probe

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testPEMCert(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestLoadCAPool(t *testing.T) {
	dir := t.TempDir()
	validPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(validPath, testPEMCert(t), 0o600); err != nil {
		t.Fatal(err)
	}
	pool, err := LoadCAPool(validPath)
	if err != nil {
		t.Fatalf("LoadCAPool valid: %v", err)
	}
	if pool == nil {
		t.Fatal("LoadCAPool returned nil pool")
	}
	if _, err := LoadCAPool(filepath.Join(dir, "missing.pem")); err == nil {
		t.Fatal("LoadCAPool accepted missing file")
	}
	if _, err := LoadCAPool(dir); err == nil {
		t.Fatal("LoadCAPool accepted directory")
	}
	badPath := filepath.Join(dir, "bad.pem")
	if err := os.WriteFile(badPath, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCAPool(badPath); err == nil {
		t.Fatal("LoadCAPool accepted invalid PEM")
	}
	emptyPath := filepath.Join(dir, "empty.pem")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCAPool(emptyPath); err == nil {
		t.Fatal("LoadCAPool accepted empty file")
	}
}
