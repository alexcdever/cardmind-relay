package probe_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/libp2p/go-libp2p/core/peer"
)

func TestKeygenCreatesPrivateIdentityAndServiceReloadsSamePeer(t *testing.T) {
	bin := probeBinary(t)
	root := newPrivateDir(t)
	keyPath := filepath.Join(root, "nested", "probe.key")
	res := runCLI(t, bin, "keygen", "-key", keyPath)
	if res.code != 0 {
		t.Fatalf("keygen exit = %d stdout=%q stderr=%q", res.code, res.stdout, res.stderr)
	}
	if !strings.HasSuffix(res.stdout, "\n") || strings.Count(res.stdout, "\n") != 1 {
		t.Fatalf("keygen stdout must be one line: %q", res.stdout)
	}
	idText := strings.TrimSuffix(res.stdout, "\n")
	if idText != strings.TrimSpace(idText) || strings.ContainsAny(idText, " \t") {
		t.Fatalf("keygen stdout has extra whitespace: %q", res.stdout)
	}
	if _, err := peer.Decode(idText); err != nil {
		t.Fatalf("keygen stdout is not one peer ID: %q: %v", idText, err)
	}
	info, err := os.Lstat(keyPath)
	if err != nil {
		t.Fatalf("stat key: %v", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode = %v, want regular 0600", info.Mode())
	}
	dirInfo, err := os.Lstat(filepath.Dir(keyPath))
	if err != nil {
		t.Fatalf("stat key dir: %v", err)
	}
	if !dirInfo.IsDir() || dirInfo.Mode().Perm()&0o077 != 0 {
		t.Fatalf("key dir mode = %v, want private directory", dirInfo.Mode())
	}
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	if len(keyData) == 0 {
		t.Fatal("key file is empty")
	}
	assertNoKeyLeak(t, keyData, res.stdout, res.stderr)

	second := runCLI(t, bin, "keygen", "-key", keyPath)
	if second.code == 0 {
		t.Fatalf("second keygen overwrote existing identity: %+v", second)
	}
	assertNoKeyLeak(t, keyData, second.stdout, second.stderr)
	after, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key after second keygen: %v", err)
	}
	if !bytes.Equal(keyData, after) {
		t.Fatal("second keygen changed existing key file")
	}

	svc := serviceBinary(t)
	cfgDir := newPrivateDir(t)
	wsPort, mgmtPort := freeLoopbackPort(t), freeLoopbackPort(t)
	cfgPath := writeServiceConfig(t, cfgDir, wsPort, mgmtPort, keyPath, []string{idText})
	for attempt := 0; attempt < 2; attempt++ {
		proc := startProc(t, svc, nil, "serve", "-config", cfgPath)
		waitHealthz(t, mgmtPort, idText)
		if code := proc.stop(t); code != 0 {
			t.Fatalf("service stop attempt %d = %d, stderr=%q", attempt, code, proc.stderr.String())
		}
	}
}

func TestKeygenRejectsUnsafePathDirectoryAndExtraArgs(t *testing.T) {
	bin := probeBinary(t)
	base := newPrivateDir(t)

	t.Run("missing key flag", func(t *testing.T) {
		res := runCLI(t, bin, "keygen")
		if res.code != 2 {
			t.Fatalf("exit = %d, want 2; stderr=%q", res.code, res.stderr)
		}
	})
	t.Run("empty key", func(t *testing.T) {
		res := runCLI(t, bin, "keygen", "-key", "")
		if res.code != 2 {
			t.Fatalf("exit = %d, want 2; stderr=%q", res.code, res.stderr)
		}
	})
	t.Run("extra positional", func(t *testing.T) {
		path := filepath.Join(base, "extra.key")
		res := runCLI(t, bin, "keygen", "-key", path, "extra")
		if res.code != 2 {
			t.Fatalf("exit = %d, want 2; stderr=%q", res.code, res.stderr)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("extra positional created key file: %v", err)
		}
	})
	t.Run("unknown flag", func(t *testing.T) {
		path := filepath.Join(base, "unknown.key")
		res := runCLI(t, bin, "keygen", "-key", path, "-insecure")
		if res.code != 2 {
			t.Fatalf("exit = %d, want 2; stderr=%q", res.code, res.stderr)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("unknown flag created key file: %v", err)
		}
	})
	t.Run("relative path", func(t *testing.T) {
		res := runCLIInDir(t, bin, base, nil, "keygen", "-key", "relative.key")
		if res.code != 2 {
			t.Fatalf("exit = %d, want 2; stderr=%q", res.code, res.stderr)
		}
		if _, err := os.Lstat(filepath.Join(base, "relative.key")); !os.IsNotExist(err) {
			t.Fatalf("relative path created key file: %v", err)
		}
	})
	t.Run("dirty path", func(t *testing.T) {
		res := runCLI(t, bin, "keygen", "-key", base+string(filepath.Separator)+"."+string(filepath.Separator)+"dirty.key")
		if res.code != 2 {
			t.Fatalf("exit = %d, want 2; stderr=%q", res.code, res.stderr)
		}
	})
	t.Run("root path", func(t *testing.T) {
		res := runCLI(t, bin, "keygen", "-key", string(filepath.Separator))
		if res.code != 2 {
			t.Fatalf("exit = %d, want 2; stderr=%q", res.code, res.stderr)
		}
	})
	t.Run("open directory", func(t *testing.T) {
		open := filepath.Join(base, "open")
		if err := os.Mkdir(open, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(open, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(open, 0o700) })
		path := filepath.Join(open, "k.key")
		res := runCLI(t, bin, "keygen", "-key", path)
		if res.code != 1 {
			t.Fatalf("exit = %d, want 1; stderr=%q", res.code, res.stderr)
		}
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("open dir left key file: %v", err)
		}
	})
	t.Run("symlink directory", func(t *testing.T) {
		target := newPrivateDir(t)
		link := filepath.Join(base, "linked")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(link, "k.key")
		res := runCLI(t, bin, "keygen", "-key", path)
		if res.code != 1 {
			t.Fatalf("exit = %d, want 1; stderr=%q", res.code, res.stderr)
		}
		if _, err := os.Lstat(filepath.Join(target, "k.key")); !os.IsNotExist(err) {
			t.Fatalf("symlink dir wrote through link: %v", err)
		}
	})
	t.Run("parent is file", func(t *testing.T) {
		parent := filepath.Join(base, "not-a-dir")
		if err := os.WriteFile(parent, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		res := runCLI(t, bin, "keygen", "-key", filepath.Join(parent, "k.key"))
		if res.code != 1 {
			t.Fatalf("exit = %d, want 1; stderr=%q", res.code, res.stderr)
		}
	})
	t.Run("existing file not overwritten", func(t *testing.T) {
		path := filepath.Join(base, "existing.key")
		original := []byte("synthetic-existing-content")
		if err := os.WriteFile(path, original, 0o600); err != nil {
			t.Fatal(err)
		}
		res := runCLI(t, bin, "keygen", "-key", path)
		if res.code != 1 {
			t.Fatalf("exit = %d, want 1; stderr=%q", res.code, res.stderr)
		}
		after, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, original) {
			t.Fatal("existing file was overwritten")
		}
	})
	t.Run("existing symlink not followed", func(t *testing.T) {
		target := filepath.Join(base, "real-target")
		if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(base, "existing-link")
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		res := runCLI(t, bin, "keygen", "-key", link)
		if res.code != 1 {
			t.Fatalf("exit = %d, want 1; stderr=%q", res.code, res.stderr)
		}
		after, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != "keep" {
			t.Fatal("keygen followed existing symlink and overwrote target")
		}
	})
}
