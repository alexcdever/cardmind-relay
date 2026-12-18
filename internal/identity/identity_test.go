package identity

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/libp2p/go-libp2p/core/crypto"
)

func newTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod temp dir: %v", err)
	}
	return dir
}

func makeKey(t *testing.T, typ int) []byte {
	t.Helper()
	priv, _, err := crypto.GenerateKeyPair(typ, 0)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	raw, err := crypto.MarshalPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	return raw
}

func TestInitCreatesPrivateIdentityAndRefusesOverwrite(t *testing.T) {
	dir := newTestDir(t)
	keyPath := filepath.Join(dir, "identity.key")
	id, err := Init(keyPath)
	if err != nil {
		t.Fatalf("Init: %v", err)
	}
	if id == "" {
		t.Fatal("Init returned empty peer ID")
	}
	info, err := os.Lstat(keyPath)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("key mode = %v, want regular 0600", info.Mode())
	}
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	loaded, err := Load(keyPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.ID != id {
		t.Fatalf("Load ID = %s, want %s", loaded.ID, id)
	}
	if loaded.Key.Type() != crypto.Ed25519 {
		t.Fatalf("key type = %v, want Ed25519", loaded.Key.Type())
	}
	_, secondErr := Init(keyPath)
	if secondErr == nil {
		t.Fatal("second Init succeeded, want overwrite refusal")
	}
	after, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key after overwrite: %v", err)
	}
	if !bytes.Equal(raw, after) {
		t.Fatal("second Init changed identity file")
	}
	for _, encoded := range []string{hex.EncodeToString(raw), base64.StdEncoding.EncodeToString(raw)} {
		if bytes.Contains([]byte(secondErr.Error()), []byte(encoded)) {
			t.Fatal("error leaked key material")
		}
	}
}

func TestLoadRejectsUnsafeOrInvalidIdentity(t *testing.T) {
	validKey := makeKey(t, crypto.Ed25519)
	secpKey := makeKey(t, crypto.Secp256k1)

	makeCase := func(t *testing.T, prepare func(t *testing.T, keyPath string)) string {
		t.Helper()
		dir := newTestDir(t)
		keyPath := filepath.Join(dir, "identity.key")
		prepare(t, keyPath)
		return keyPath
	}

	cases := []struct {
		name    string
		prepare func(t *testing.T, keyPath string)
	}{
		{"missing", func(t *testing.T, keyPath string) {}},
		{"bad permissions", func(t *testing.T, keyPath string) {
			if err := os.WriteFile(keyPath, validKey, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink", func(t *testing.T, keyPath string) {
			target := filepath.Join(newTestDir(t), "target.key")
			if err := os.WriteFile(target, validKey, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, keyPath); err != nil {
				t.Fatal(err)
			}
		}},
		{"invalid content", func(t *testing.T, keyPath string) {
			if err := os.WriteFile(keyPath, []byte("not a key"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"non ed25519", func(t *testing.T, keyPath string) {
			if err := os.WriteFile(keyPath, secpKey, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"empty file", func(t *testing.T, keyPath string) {
			if err := os.WriteFile(keyPath, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory", func(t *testing.T, keyPath string) {
			if err := os.Mkdir(keyPath, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"oversized content", func(t *testing.T, keyPath string) {
			if err := os.WriteFile(keyPath, bytes.Repeat([]byte{1}, 5000), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"unsafe parent dir", func(t *testing.T, keyPath string) {
			if err := os.Chmod(filepath.Dir(keyPath), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(keyPath, validKey, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keyPath := makeCase(t, tc.prepare)
			if _, err := Load(keyPath); err == nil {
				t.Fatalf("Load(%s) succeeded, want failure", tc.name)
			}
		})
	}

	t.Run("relative path", func(t *testing.T) {
		if _, err := Load("identity.key"); err == nil {
			t.Fatal("Load(relative) succeeded, want failure")
		}
	})
	t.Run("dirty path", func(t *testing.T) {
		dir := newTestDir(t)
		keyPath := filepath.Join(dir, "identity.key")
		if err := os.WriteFile(keyPath, validKey, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir + "/./identity.key"); err == nil {
			t.Fatal("Load(dirty path) succeeded, want failure")
		}
	})
}

func TestInitRejectsUnsafePath(t *testing.T) {
	t.Run("relative path", func(t *testing.T) {
		if _, err := Init("identity.key"); err == nil {
			t.Fatal("Init(relative) succeeded, want failure")
		}
	})
	t.Run("unsafe parent dir", func(t *testing.T) {
		dir := newTestDir(t)
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		keyPath := filepath.Join(dir, "identity.key")
		if _, err := Init(keyPath); err == nil {
			t.Fatal("Init in group-readable dir succeeded, want failure")
		}
		if _, err := os.Lstat(keyPath); !os.IsNotExist(err) {
			t.Fatalf("identity file was created in unsafe dir: %v", err)
		}
	})
	t.Run("symlink parent dir", func(t *testing.T) {
		outer := newTestDir(t)
		realDir := newTestDir(t)
		linkDir := filepath.Join(outer, "link")
		if err := os.Symlink(realDir, linkDir); err != nil {
			t.Fatal(err)
		}
		if _, err := Init(filepath.Join(linkDir, "identity.key")); err == nil {
			t.Fatal("Init via symlinked dir succeeded, want failure")
		}
	})
	t.Run("existing symlink target", func(t *testing.T) {
		dir := newTestDir(t)
		target := filepath.Join(dir, "target")
		keyPath := filepath.Join(dir, "identity.key")
		if err := os.WriteFile(target, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, keyPath); err != nil {
			t.Fatal(err)
		}
		if _, err := Init(keyPath); err == nil {
			t.Fatal("Init over symlink succeeded, want failure")
		}
	})
	t.Run("parent is file", func(t *testing.T) {
		dir := newTestDir(t)
		blocker := filepath.Join(dir, "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Init(filepath.Join(blocker, "identity.key")); err == nil {
			t.Fatal("Init with file parent succeeded, want failure")
		}
	})
}
