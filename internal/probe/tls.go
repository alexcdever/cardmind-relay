package probe

import (
	"crypto/x509"
	"errors"
	"os"
)

// LoadCAPool loads a PEM CA bundle for local test use.
func LoadCAPool(path string) (*x509.CertPool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("CA file unavailable")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, errors.New("CA file contains no certificate")
	}
	return pool, nil
}
