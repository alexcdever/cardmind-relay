package identity

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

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
	if _, err := os.Lstat(keyPath); err == nil {
		return "", errors.New("identity already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("identity stat failed: %w", err)
	}

	priv, pub, err := crypto.GenerateKeyPair(crypto.Ed25519, 0)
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
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Identity{}, errors.New("identity must be a regular file")
	}
	if info.Mode().Perm() != 0o600 {
		return Identity{}, errors.New("identity file permissions must be 0600")
	}
	if !ownedByCurrentUser(info) {
		return Identity{}, errors.New("identity file owner mismatch")
	}
	data, err := readIdentityFile(keyPath, info)
	if err != nil {
		return Identity{}, err
	}
	priv, err := crypto.UnmarshalPrivateKey(data)
	if err != nil || priv.Type() != crypto.Ed25519 {
		return Identity{}, errors.New("identity content is not a valid Ed25519 key")
	}
	id, err := peer.IDFromPublicKey(priv.GetPublic())
	if err != nil {
		return Identity{}, fmt.Errorf("derive peer ID: %w", err)
	}
	return Identity{Key: priv, ID: id}, nil
}

func validatePath(keyPath string) error {
	if keyPath == "" || !filepath.IsAbs(keyPath) || filepath.Clean(keyPath) != keyPath {
		return errors.New("identity path must be absolute and clean")
	}
	if keyPath == string(filepath.Separator) {
		return errors.New("identity path must name a file")
	}
	return nil
}

func ensurePrivateDir(dir string) error {
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create identity directory: %w", err)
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
	if !ownedByCurrentUser(info) {
		return errors.New("identity directory owner mismatch")
	}
	return nil
}

func ownedByCurrentUser(info os.FileInfo) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return !ok || int(st.Uid) == os.Getuid()
}

func writeExclusive(keyPath string, raw []byte) error {
	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return errors.New("identity already exists")
		}
		return fmt.Errorf("create identity file: %w", err)
	}
	_, writeErr := f.Write(raw)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(keyPath)
		if writeErr != nil {
			return fmt.Errorf("write identity file: %w", writeErr)
		}
		return fmt.Errorf("close identity file: %w", closeErr)
	}
	return nil
}

func readIdentityFile(keyPath string, expected os.FileInfo) ([]byte, error) {
	f, err := os.OpenFile(keyPath, os.O_RDONLY, 0)
	if err != nil {
		return nil, fmt.Errorf("open identity file: %w", err)
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat identity file: %w", err)
	}
	if !os.SameFile(expected, current) || !current.Mode().IsRegular() {
		return nil, errors.New("identity file changed while reading")
	}
	if current.Size() > maxIdentityBytes {
		return nil, errors.New("identity file too large")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxIdentityBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read identity file: %w", err)
	}
	if len(data) == 0 || len(data) > maxIdentityBytes {
		return nil, errors.New("identity file content invalid")
	}
	return data, nil
}
