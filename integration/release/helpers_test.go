package release_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	scriptTimeout = 150 * time.Second
	buildTimeout  = 120 * time.Second
	cmdTimeout    = 20 * time.Second
)

type cmdResult struct {
	stdout   string
	stderr   string
	code     int
	duration time.Duration
}

var (
	trackedMu   sync.Mutex
	trackedDirs []string
	nativeMu    sync.Mutex
	nativeDir   string
	nativeBins  = map[string]string{}
	nativeErr   error

	sharedMu    sync.Mutex
	sharedTried bool
	sharedDir   string
	sharedRes   cmdResult
	sharedErr   error
)

func TestMain(m *testing.M) {
	code := m.Run()
	trackedMu.Lock()
	dirs := append([]string(nil), trackedDirs...)
	trackedDirs = nil
	trackedMu.Unlock()
	for _, dir := range dirs {
		_ = os.RemoveAll(dir)
	}
	if nativeDir != "" {
		_ = os.RemoveAll(nativeDir)
	}
	os.Exit(code)
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root, err := filepath.Abs(filepath.Join(wd, "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

func packageScriptPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "scripts", "package-release.sh")
}

func testEnv() []string {
	out := make([]string, 0, len(os.Environ())+3)
	for _, kv := range os.Environ() {
		key := strings.SplitN(kv, "=", 2)[0]
		switch key {
		case "GOPROXY", "GOTOOLCHAIN", "GIT_TERMINAL_PROMPT":
			continue
		}
		out = append(out, kv)
	}
	out = append(out, "GOPROXY=off", "GOTOOLCHAIN=local", "GIT_TERMINAL_PROMPT=0")
	return out
}

func envWith(base []string, overrides map[string]string) []string {
	keys := map[string]bool{}
	for k := range overrides {
		keys[k] = true
	}
	out := make([]string, 0, len(base)+len(overrides))
	for _, kv := range base {
		key := strings.SplitN(kv, "=", 2)[0]
		if keys[key] {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func runCmdRaw(dir string, env []string, timeout time.Duration, name string, args ...string) (cmdResult, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	res := cmdResult{stdout: stdout.String(), stderr: stderr.String(), duration: time.Since(start)}
	if ctx.Err() == context.DeadlineExceeded {
		return res, fmt.Errorf("command timed out after %s: %s %s", timeout, name, strings.Join(args, " "))
	}
	if ctx.Err() != nil {
		return res, fmt.Errorf("command canceled: %s %s: %w", name, strings.Join(args, " "), ctx.Err())
	}
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return res, fmt.Errorf("run %s: %w", name, err)
		}
		res.code = exitErr.ExitCode()
	}
	return res, nil
}

func runCmd(t *testing.T, dir string, env []string, timeout time.Duration, name string, args ...string) cmdResult {
	t.Helper()
	res, err := runCmdRaw(dir, env, timeout, name, args...)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func trackDir(dir string) {
	trackedMu.Lock()
	trackedDirs = append(trackedDirs, dir)
	trackedMu.Unlock()
}

func removeTrackedDir(t *testing.T, dir string) {
	t.Helper()
	if dir == "" {
		return
	}
	if !strings.HasPrefix(dir, "/tmp/cardmind-relay-release.") {
		t.Fatalf("refusing to remove unexpected path %q", dir)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Errorf("cleanup release dir %s: %v", dir, err)
	}
}

func runPackageScriptRaw(dir string, env []string, args ...string) (cmdResult, error) {
	allArgs := append([]string{packageScriptPathIn(dir)}, args...)
	return runCmdRaw(dir, env, scriptTimeout, "bash", allArgs...)
}

func packageScriptPathIn(dir string) string {
	return filepath.Join(dir, "scripts", "package-release.sh")
}

func parseReleasePathValue(stdout string) (string, error) {
	trimmed := strings.TrimRight(stdout, "\n")
	if trimmed == "" {
		return "", errors.New("empty stdout")
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) != 1 || strings.TrimSpace(lines[0]) == "" {
		return "", fmt.Errorf("stdout must contain exactly one path line, got %q", stdout)
	}
	p := lines[0]
	if p != strings.TrimSpace(p) {
		return "", fmt.Errorf("path line has surrounding whitespace: %q", p)
	}
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return "", fmt.Errorf("path must be absolute and clean: %q", p)
	}
	if !strings.HasPrefix(p, "/tmp/cardmind-relay-release.") {
		return "", fmt.Errorf("path must be under /tmp/cardmind-relay-release.*: %q", p)
	}
	info, err := os.Lstat(p)
	if err != nil {
		return "", fmt.Errorf("release path missing: %v", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("release path is not a real directory: %s", p)
	}
	if info.Mode().Perm() != 0o700 {
		return "", fmt.Errorf("release dir mode = %o, want 0700", info.Mode().Perm())
	}
	return p, nil
}

func parseReleasePath(t *testing.T, res cmdResult) string {
	t.Helper()
	if res.code != 0 {
		t.Fatalf("package script exit = %d, stderr=%q, stdout=%q", res.code, res.stderr, res.stdout)
	}
	p, err := parseReleasePathValue(res.stdout)
	if err != nil {
		t.Fatalf("parse release path: %v", err)
	}
	trackDir(p)
	return p
}

func sharedReleaseRun(t *testing.T) (string, cmdResult) {
	t.Helper()
	root := repoRoot(t)
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if !sharedTried {
		sharedTried = true
		res, err := runPackageScriptRaw(root, testEnv())
		sharedRes = res
		if err != nil {
			sharedErr = err
		} else if res.code != 0 {
			sharedErr = fmt.Errorf("package script exit %d, stderr=%q stdout=%q", res.code, res.stderr, res.stdout)
		} else {
			p, perr := parseReleasePathValue(res.stdout)
			if perr != nil {
				sharedErr = perr
			} else {
				sharedDir = p
				trackDir(p)
			}
		}
	}
	if sharedErr != nil {
		t.Fatalf("shared package release failed: %v", sharedErr)
	}
	return sharedDir, sharedRes
}

func sharedRelease(t *testing.T) string {
	t.Helper()
	dir, _ := sharedReleaseRun(t)
	return dir
}

func runPackageScript(t *testing.T, extraEnv map[string]string, args ...string) cmdResult {
	t.Helper()
	env := testEnv()
	if len(extraEnv) > 0 {
		env = envWith(env, extraEnv)
	}
	res, err := runPackageScriptRaw(repoRoot(t), env, args...)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func nativeBinary(t *testing.T, pkg, name string) string {
	t.Helper()
	nativeMu.Lock()
	defer nativeMu.Unlock()
	if p, ok := nativeBins[pkg]; ok {
		return p
	}
	if nativeErr != nil {
		t.Fatalf("native build previously failed: %v", nativeErr)
	}
	if nativeDir == "" {
		dir, err := os.MkdirTemp("", "p04-release-native-*")
		if err != nil {
			nativeErr = err
			t.Fatalf("create native build dir: %v", err)
		}
		nativeDir = dir
	}
	out := filepath.Join(nativeDir, name)
	res := runCmd(t, repoRoot(t), testEnv(), buildTimeout, "go", "build", "-mod=readonly", "-trimpath", "-o", out, pkg)
	if res.code != 0 {
		nativeErr = fmt.Errorf("go build %s exit %d: %s", pkg, res.code, res.stderr)
		t.Fatal(nativeErr)
	}
	nativeBins[pkg] = out
	return out
}

func serviceBinary(t *testing.T) string {
	t.Helper()
	return nativeBinary(t, "./cmd/cardmind-relay", "cardmind-relay")
}

func probeBinary(t *testing.T) string {
	t.Helper()
	return nativeBinary(t, "./cmd/relay-probe", "relay-probe")
}

func sha256FileHex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sha256BytesHex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

var (
	hexHashPattern              = regexp.MustCompile(`^[0-9a-f]{64}$`)
	gitHashPattern              = regexp.MustCompile(`^[0-9a-f]{40}$`)
	shaLinePattern              = regexp.MustCompile(`^([0-9a-f]{64})  (.+)$`)
	legacySessionSigningKeyLine = regexp.MustCompile(`(?mi)^[ \t]*session_signing_key[ \t]*=`)
)

func assertNoLegacySessionSigningKeyLine(t *testing.T, label, text string) {
	t.Helper()
	if legacySessionSigningKeyLine.MatchString(text) {
		t.Fatalf("%s contains legacy config key session_signing_key=", label)
	}
}

func assertIdempotentLicenseEnvInstall(t *testing.T, label, text string) {
	t.Helper()
	const guard = "sudo test -e /etc/cardmind-relay-go/license.env ||"
	if !strings.Contains(text, guard) {
		t.Fatalf("%s license.env creation missing test -e guard", label)
	}
	lines := strings.Split(text, "\n")
	total, guarded := 0, 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "sudo install") ||
			!strings.Contains(trimmed, "/dev/null") ||
			!strings.Contains(trimmed, "license.env") {
			continue
		}
		total++
		if strings.Contains(trimmed, guard) {
			guarded++
			continue
		}
		if i > 0 && strings.Contains(strings.TrimSpace(lines[i-1]), guard) {
			guarded++
		}
	}
	if total == 0 || total != guarded {
		t.Fatalf("%s license.env creation is not idempotent: install=%d guarded=%d", label, total, guarded)
	}
}

func docSection(t *testing.T, label, text, start, end string) string {
	t.Helper()
	startIndex := strings.Index(text, start)
	endIndex := strings.Index(text, end)
	if startIndex < 0 || endIndex < 0 || endIndex <= startIndex {
		t.Fatalf("%s section boundaries missing: start=%d end=%d", label, startIndex, endIndex)
	}
	return text[startIndex:endIndex]
}

func TestLegacySessionSigningKeyLinePattern(t *testing.T) {
	for _, line := range []string{
		"session_signing_key = secret",
		"  session_signing_key=secret",
		"SESSION_SIGNING_KEY = secret",
	} {
		if !legacySessionSigningKeyLine.MatchString(line) {
			t.Fatalf("legacy pattern did not match %q", line)
		}
	}
	for _, line := range []string{
		"RELAY_SESSION_SIGNING_KEY = secret",
		"RELAY_SESSION_SIGNING_KEY=secret",
		"`RELAY_SESSION_SIGNING_KEY`",
	} {
		if legacySessionSigningKeyLine.MatchString(line) {
			t.Fatalf("legacy pattern falsely matched new env %q", line)
		}
	}
}

func verifySHA256SUMS(t *testing.T, dir string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		t.Fatalf("read SHA256SUMS: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Fatal("SHA256SUMS is empty")
	}
	list := map[string]string{}
	for i, line := range lines {
		m := shaLinePattern.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("SHA256SUMS line %d malformed: %q", i+1, line)
		}
		rel := m[2]
		if filepath.IsAbs(rel) || filepath.Clean(rel) != rel || strings.HasPrefix(rel, "../") || rel == ".." {
			t.Fatalf("SHA256SUMS line %d has unsafe path: %q", i+1, rel)
		}
		if rel == "SHA256SUMS" {
			t.Fatal("SHA256SUMS must not list itself")
		}
		if _, dup := list[rel]; dup {
			t.Fatalf("SHA256SUMS duplicate entry for %s", rel)
		}
		list[rel] = m[1]
	}
	files, dirs, err := walkRelease(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := dirs["."]; !ok {
		t.Fatal("release root missing from walk")
	}
	for rel := range files {
		if rel == "SHA256SUMS" {
			continue
		}
		want, ok := list[rel]
		if !ok {
			t.Fatalf("file %s is not covered by SHA256SUMS", rel)
		}
		got, err := sha256FileHex(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("hash %s: %v", rel, err)
		}
		if !hexHashPattern.MatchString(want) || got != want {
			t.Fatalf("SHA256SUMS entry for %s = %s, actual %s", rel, want, got)
		}
	}
	for rel := range list {
		if _, ok := files[rel]; !ok {
			t.Fatalf("SHA256SUMS lists missing file %s", rel)
		}
	}
	return list
}

func walkRelease(dir string) (map[string]os.FileMode, map[string]os.FileMode, error) {
	files := map[string]os.FileMode{}
	dirs := map[string]os.FileMode{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("unexpected symlink in release: %s", rel)
		}
		if info.IsDir() {
			dirs[rel] = info.Mode().Perm()
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unexpected non-regular file in release: %s", rel)
		}
		files[rel] = info.Mode().Perm()
		return nil
	})
	return files, dirs, err
}

func gitHead(t *testing.T) string {
	t.Helper()
	res := runCmd(t, repoRoot(t), testEnv(), cmdTimeout, "git", "rev-parse", "HEAD")
	if res.code != 0 {
		t.Fatalf("git rev-parse HEAD exit %d: %s", res.code, res.stderr)
	}
	head := strings.TrimSpace(res.stdout)
	if !gitHashPattern.MatchString(head) {
		t.Fatalf("unexpected HEAD hash %q", head)
	}
	return head
}
