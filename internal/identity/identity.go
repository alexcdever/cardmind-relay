package identity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/libp2p/go-libp2p/core/crypto"
	"github.com/libp2p/go-libp2p/core/peer"
)

const maxIdentityBytes = 4096

// Identity is a loaded relay private key and its public peer ID.
type Identity struct {
	Key crypto.PrivKey
	ID  peer.ID
}

// Init creates a new Ed25519 identity file with mode 0600 inside a private
// directory. It never overwrites an existing file.
func Init(keyPath string) (peer.ID, error) {
	if err := validatePath(keyPath); err != nil {
		return "", err
	}
	if err := ensurePrivateDir(filepath.Dir(keyPath)); err != nil {
		return "", err
	}
	priv, pub, err := crypto.GenerateEd25519Key(rand.Reader)
	if err != nil {
		return "", fmt.Errorf("generate identity: %w", err)
	}
	raw, err := crypto.MarshalPrivateKey(priv)
	if err != nil {
		return "", fmt.Errorf("marshal identity: %w", err)
	}
	if err := writeExclusive(keyPath, raw); err != nil {
		return "", err
	}
	id, err := peer.IDFromPublicKey(pub)
	if err != nil {
		return "", fmt.Errorf("derive peer ID: %w", err)
	}
	return id, nil
}

// Load validates an identity file and its parent directory, then returns the
// parsed Ed25519 key and public peer ID.
func Load(keyPath string) (Identity, error) {
	if err := validatePath(keyPath); err != nil {
		return Identity{}, err
	}
	if err := validatePrivateDir(filepath.Dir(keyPath)); err != nil {
		return Identity{}, err
	}
	info, err := os.Lstat(keyPath)
	if err != nil {
		return Identity{}, fmt.Errorf("identity file unavailable: %w", err)
	}
	if err := validateFileInfo(info); err != nil {
		return Identity{}, err
	}
	data, err := readIdentityFile(keyPath)
	if err != nil {
		return Identity{}, err
	}
	return parseIdentity(data)
}

func validatePath(keyPath string) error {
	if !cleanAbsPath(keyPath) {
		return errors.New("identity path must be absolute and clean")
	}
	if keyPath == string(filepath.Separator) {
		return errors.New("identity path must name a file")
	}
	return nil
}

func cleanAbsPath(path string) bool {
	return path != "" && filepath.IsAbs(path) && filepath.Clean(path) == path
}

func validateFileInfo(info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return errors.New("identity must be a regular file")
	}
	if info.Mode().Perm() != 0o600 {
		return errors.New("identity file permissions must be 0600")
	}
	return nil
}

func ensurePrivateDir(dir string) error {
	_, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if mkdirErr := os.MkdirAll(dir, 0o700); mkdirErr != nil {
			return fmt.Errorf("create identity directory: %w", mkdirErr)
		}
	} else if err != nil {
		return fmt.Errorf("identity directory unavailable: %w", err)
	}
	return validatePrivateDir(dir)
}

func validatePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("identity directory unavailable: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("identity directory must be a real directory")
	}
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("identity directory permissions too open")
	}
	return nil
}

func writeExclusive(keyPath string, raw []byte) error {
	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("identity already exists")
		}
		return fmt.Errorf("create identity file: %w", err)
	}
	if _, err := f.Write(raw); err != nil {
		_ = f.Close()
		_ = os.Remove(keyPath)
		return fmt.Errorf("write identity file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(keyPath)
		return fmt.Errorf("close identity file: %w", err)
	}
	return nil
}

func readIdentityFile(keyPath string) ([]byte, error) {
	f, err := os.Open(keyPath)
	if err != nil {
		return nil, fmt.Errorf("open identity file: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat identity file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("identity must be a regular file")
	}
	if info.Size() > maxIdentityBytes {
		return nil, errors.New("identity file too large")
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, fmt.Errorf("read identity file: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("identity file empty")
	}
	return data, nil
}

var errInvalidIdentity = errors.New("identity content is not a valid Ed25519 key")

func parseIdentity(data []byte) (Identity, error) {
	priv, err := crypto.UnmarshalPrivateKey(data)
	if err != nil || priv.Type() != crypto.Ed25519 {
		return Identity{}, errInvalidIdentity
	}
	if err := validateEd25519Material(data, priv); err != nil {
		return Identity{}, err
	}
	id, err := peer.IDFromPublicKey(priv.GetPublic())
	if err != nil {
		return Identity{}, fmt.Errorf("derive peer ID: %w", err)
	}
	return Identity{Key: priv, ID: id}, nil
}

func validateEd25519Material(data []byte, priv crypto.PrivKey) error {
	canonical, err := crypto.MarshalPrivateKey(priv)
	if err != nil {
		return errInvalidIdentity
	}
	if !bytes.Equal(canonical, data) {
		return errInvalidIdentity
	}
	raw, err := priv.Raw()
	if err != nil {
		return errInvalidIdentity
	}
	if len(raw) != ed25519.PrivateKeySize {
		return errInvalidIdentity
	}
	return validateDerivedPublicKey(priv, raw)
}

func validateDerivedPublicKey(priv crypto.PrivKey, raw []byte) error {
	derived := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
	publicBytes := derived[ed25519.SeedSize:]
	if !bytes.Equal(raw[ed25519.SeedSize:], publicBytes) {
		return errInvalidIdentity
	}
	embeddedPublic, err := priv.GetPublic().Raw()
	if err != nil {
		return errInvalidIdentity
	}
	if !bytes.Equal(embeddedPublic, publicBytes) {
		return errInvalidIdentity
	}
	return nil
}
