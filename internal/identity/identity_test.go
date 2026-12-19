package identity

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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

func writeKeyFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
	// os.WriteFile 的权限会被 umask 屏蔽，必须显式 chmod 才能得到调用方要求的权限，
	// 否则「权限过宽」用例的前提在 umask 0077 下不成立。
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %s to %04o: %v", path, mode.Perm(), err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != mode.Perm() {
		t.Fatalf("fixture wrote %s with mode %04o, want %04o", path, got, mode.Perm())
	}
}

// TestWriteKeyFileSetsRequestedModeRegardlessOfUmask 锁死夹具契约：writeKeyFile 落盘的权限
// 必须等于调用方要求的权限，与当前 umask 无关。os.WriteFile 的权限会被 umask 屏蔽，
// 夹具若不显式 chmod，「权限过宽」用例的前提就不成立。
func TestWriteKeyFileSetsRequestedModeRegardlessOfUmask(t *testing.T) {
	previous := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(previous) })

	dir := newTestDir(t)
	for _, mode := range []os.FileMode{0o600, 0o640, 0o644} {
		path := filepath.Join(dir, fmt.Sprintf("key-%04o", mode))
		writeKeyFile(t, path, []byte("fixture"), mode)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := info.Mode().Perm(); got != mode.Perm() {
			t.Fatalf("fixture wrote %s with mode %04o, want %04o: 夹具没把权限设成要求的值", path, got, mode.Perm())
		}
	}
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
	priv, err := crypto.UnmarshalPrivateKey(raw)
	if err != nil || priv.Type() != crypto.Ed25519 {
		t.Fatalf("key is not Ed25519: %v", err)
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
	if secondErr == nil || !strings.Contains(secondErr.Error(), "already exists") {
		t.Fatalf("second Init error = %v, want already exists", secondErr)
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

func TestInitCreatesMissingPrivateDirectory(t *testing.T) {
	dir := newTestDir(t)
	keyPath := filepath.Join(dir, "nested", "identity.key")
	if _, err := Init(keyPath); err != nil {
		t.Fatalf("Init in new nested dir: %v", err)
	}
	info, err := os.Lstat(filepath.Dir(keyPath))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("created dir mode = %v, want private", info.Mode().Perm())
	}
}

func TestInitRejectsUncreatableDirectory(t *testing.T) {
	dir := newTestDir(t)
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	_, err := Init(filepath.Join(locked, "new", "identity.key"))
	if err == nil || !strings.Contains(err.Error(), "create identity directory") {
		t.Fatalf("Init in read-only dir error = %v", err)
	}
}

func TestPathAndDirectoryRejections(t *testing.T) {
	dir := newTestDir(t)
	valid := makeKey(t, crypto.Ed25519)
	fileDir := newTestDir(t)
	parentFile := filepath.Join(fileDir, "not-a-dir")
	writeKeyFile(t, parentFile, valid, 0o600)
	linkDirOuter := newTestDir(t)
	linkDir := filepath.Join(linkDirOuter, "link")
	if err := os.Symlink(dir, linkDir); err != nil {
		t.Fatal(err)
	}
	openDir := newTestDir(t)
	if err := os.Chmod(openDir, 0o755); err != nil {
		t.Fatal(err)
	}
	keyInOpenDir := filepath.Join(openDir, "identity.key")
	writeKeyFile(t, keyInOpenDir, valid, 0o600)
	validKeyPath := filepath.Join(dir, "valid.key")
	writeKeyFile(t, validKeyPath, valid, 0o600)
	existingSymlink := filepath.Join(dir, "existing-link")
	if err := os.Symlink(validKeyPath, existingSymlink); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
		op   string
		want string
	}{
		{"init empty path", "", "init", "absolute and clean"},
		{"load empty path", "", "load", "absolute and clean"},
		{"init relative path", "identity.key", "init", "absolute and clean"},
		{"load relative path", "identity.key", "load", "absolute and clean"},
		{"init dirty path", dir + "/./identity.key", "init", "absolute and clean"},
		{"load dirty path", dir + "/./valid.key", "load", "absolute and clean"},
		{"init root path", string(filepath.Separator), "init", "must name a file"},
		{"load root path", string(filepath.Separator), "load", "must name a file"},
		{"init parent file", filepath.Join(parentFile, "identity.key"), "init", "real directory"},
		{"load parent file", filepath.Join(parentFile, "identity.key"), "load", "real directory"},
		{"init symlink parent", filepath.Join(linkDir, "identity.key"), "init", "real directory"},
		{"load symlink parent", filepath.Join(linkDir, "valid.key"), "load", "real directory"},
		{"init open parent", filepath.Join(openDir, "identity.key"), "init", "permissions too open"},
		{"load open parent", keyInOpenDir, "load", "permissions too open"},
		{"init existing symlink", existingSymlink, "init", "already exists"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var err error
			if tc.op == "init" {
				_, err = Init(tc.path)
			} else {
				_, err = Load(tc.path)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s error = %v, want substring %q", tc.name, err, tc.want)
			}
		})
	}
}

func makeRedundantEd25519Key(t *testing.T) []byte {
	t.Helper()
	priv, _, err := crypto.GenerateKeyPair(crypto.Ed25519, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := priv.Raw()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := priv.GetPublic().Raw()
	if err != nil {
		t.Fatal(err)
	}
	data := append(append([]byte(nil), raw...), pub...)
	out := []byte{0x08, 0x01, 0x12, byte(len(data))}
	return append(out, data...)
}

func makeReorderedEd25519Key(t *testing.T) []byte {
	t.Helper()
	priv, _, err := crypto.GenerateKeyPair(crypto.Ed25519, 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := priv.Raw()
	if err != nil {
		t.Fatal(err)
	}
	out := []byte{0x12, byte(len(raw))}
	out = append(out, raw...)
	return append(out, 0x08, 0x01)
}

func TestLoadRejectsUnsafeOrInvalidIdentity(t *testing.T) {
	validKey := makeKey(t, crypto.Ed25519)
	secpKey := makeKey(t, crypto.Secp256k1)
	linkTargetDir := newTestDir(t)
	linkTarget := filepath.Join(linkTargetDir, "target.key")
	writeKeyFile(t, linkTarget, validKey, 0o600)

	cases := []struct {
		name    string
		prepare func(t *testing.T, keyPath string)
		want    string
	}{
		{"missing", func(t *testing.T, keyPath string) {}, "unavailable"},
		{"bad permissions", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, validKey, 0o644)
		}, "permissions must be 0600"},
		{"symlink", func(t *testing.T, keyPath string) {
			if err := os.Symlink(linkTarget, keyPath); err != nil {
				t.Fatal(err)
			}
		}, "regular file"},
		{"directory", func(t *testing.T, keyPath string) {
			if err := os.Mkdir(keyPath, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "regular file"},
		{"invalid content", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, []byte("synthetic bad identity"), 0o600)
		}, "not a valid Ed25519 key"},
		{"non ed25519", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, secpKey, 0o600)
		}, "not a valid Ed25519 key"},
		{"tampered seed", func(t *testing.T, keyPath string) {
			data := append([]byte(nil), validKey...)
			data[5] ^= 1
			writeKeyFile(t, keyPath, data, 0o600)
		}, "not a valid Ed25519 key"},
		{"tampered public key", func(t *testing.T, keyPath string) {
			data := append([]byte(nil), validKey...)
			data[len(data)-1] ^= 1
			writeKeyFile(t, keyPath, data, 0o600)
		}, "not a valid Ed25519 key"},
		{"redundant public key encoding", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, makeRedundantEd25519Key(t), 0o600)
		}, "not a valid Ed25519 key"},
		{"reordered protobuf fields", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, makeReorderedEd25519Key(t), 0o600)
		}, "not a valid Ed25519 key"},
		{"empty file", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, nil, 0o600)
		}, "identity file empty"},
		{"one byte file", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, []byte{1}, 0o600)
		}, "not a valid Ed25519 key"},
		{"exact max invalid", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, bytes.Repeat([]byte{1}, maxIdentityBytes), 0o600)
		}, "not a valid Ed25519 key"},
		{"over max", func(t *testing.T, keyPath string) {
			writeKeyFile(t, keyPath, bytes.Repeat([]byte{1}, maxIdentityBytes+1), 0o600)
		}, "too large"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			subDir := newTestDir(t)
			keyPath := filepath.Join(subDir, "identity.key")
			tc.prepare(t, keyPath)
			_, err := Load(keyPath)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load(%s) error = %v, want substring %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestWriteExclusiveErrors(t *testing.T) {
	dir := newTestDir(t)
	existing := filepath.Join(dir, "existing")
	writeKeyFile(t, existing, []byte("x"), 0o600)
	if err := writeExclusive(existing, []byte("y")); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("writeExclusive existing error = %v", err)
	}
	missingParent := filepath.Join(dir, "missing", "file")
	if err := writeExclusive(missingParent, []byte("y")); err == nil || !strings.Contains(err.Error(), "create identity file") {
		t.Fatalf("writeExclusive missing parent error = %v", err)
	}
}
