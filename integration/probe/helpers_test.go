package probe_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

var (
	binMu     sync.Mutex
	binDir    string
	binCache  = map[string]string{}
	buildFail error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if binDir != "" {
		_ = os.RemoveAll(binDir)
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
		t.Fatalf("abs repo root: %v", err)
	}
	return root
}

func probeBinary(t *testing.T) string {
	t.Helper()
	return buildBinary(t, "./cmd/relay-probe", "relay-probe")
}

func serviceBinary(t *testing.T) string {
	t.Helper()
	return buildBinary(t, "./cmd/cardmind-relay", "cardmind-relay")
}

func buildBinary(t *testing.T, pkg, name string) string {
	t.Helper()
	binMu.Lock()
	defer binMu.Unlock()
	if path, ok := binCache[pkg]; ok {
		return path
	}
	if buildFail != nil {
		t.Fatalf("build %s: %v", pkg, buildFail)
	}
	if binDir == "" {
		dir, err := os.MkdirTemp("", "p04-probe-bin-*")
		if err != nil {
			buildFail = err
			t.Fatalf("create build dir: %v", err)
		}
		binDir = dir
	}
	out := filepath.Join(binDir, name)
	cmd := exec.Command("go", "build", "-mod=readonly", "-o", out, pkg)
	cmd.Dir = repoRoot(t)
	data, err := cmd.CombinedOutput()
	if err != nil {
		buildFail = fmt.Errorf("%w: %s", err, data)
		t.Fatalf("build %s: %v", pkg, buildFail)
	}
	binCache[pkg] = out
	return out
}

func newPrivateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("chmod temp dir: %v", err)
	}
	return dir
}

type cliResult struct {
	stdout string
	stderr string
	code   int
}

func runCLI(t *testing.T, bin string, args ...string) cliResult {
	t.Helper()
	return runCLIInDir(t, bin, "", nil, args...)
}

func runCLIInDir(t *testing.T, bin, dir string, env []string, args ...string) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if env != nil {
		cmd.Env = env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("command timed out: %s %v", bin, args)
	}
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("run command: %v", err)
		}
		code = exitErr.ExitCode()
	}
	return cliResult{stdout: stdout.String(), stderr: stderr.String(), code: code}
}

func assertNoKeyLeak(t *testing.T, keyData []byte, outputs ...string) {
	t.Helper()
	needles := [][]byte{
		keyData,
		[]byte(hex.EncodeToString(keyData)),
		[]byte(base64.StdEncoding.EncodeToString(keyData)),
	}
	for _, out := range outputs {
		for _, needle := range needles {
			if len(needle) > 0 && bytes.Contains([]byte(out), needle) {
				t.Fatal("output leaked private key material")
			}
		}
	}
}

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen random port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatalf("close random port: %v", err)
	}
	return port
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

type proc struct {
	cmd        *exec.Cmd
	stdout     *lockedBuffer
	stderr     *lockedBuffer
	lines      chan string
	done       chan error
	stdoutDone chan struct{}
	once       sync.Once
	workDir    string
	tmpDir     string
}

func startProc(t *testing.T, bin string, env []string, args ...string) *proc {
	t.Helper()
	p := &proc{
		stdout:     &lockedBuffer{},
		stderr:     &lockedBuffer{},
		lines:      make(chan string, 64),
		done:       make(chan error, 1),
		stdoutDone: make(chan struct{}),
	}
	p.workDir = t.TempDir()
	p.tmpDir = t.TempDir()
	p.cmd = exec.Command(bin, args...)
	p.cmd.Dir = p.workDir
	baseEnv := env
	if baseEnv == nil {
		baseEnv = os.Environ()
	}
	filtered := make([]string, 0, len(baseEnv)+1)
	for _, kv := range baseEnv {
		if strings.HasPrefix(kv, "TMPDIR=") {
			continue
		}
		filtered = append(filtered, kv)
	}
	p.cmd.Env = append(filtered, "TMPDIR="+p.tmpDir)
	pr, pw := io.Pipe()
	p.cmd.Stdout = pw
	p.cmd.Stderr = p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", bin, err)
	}
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			line := sc.Text()
			_, _ = p.stdout.Write([]byte(line + "\n"))
			select {
			case p.lines <- line:
			default:
			}
		}
		_ = pr.Close()
		close(p.stdoutDone)
	}()
	go func() {
		err := p.cmd.Wait()
		_ = pw.Close()
		<-p.stdoutDone
		p.done <- err
	}()
	t.Cleanup(func() { p.stop(t) })
	return p
}

func (p *proc) waitLine(t *testing.T, prefix string, timeout time.Duration) string {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case line := <-p.lines:
			if strings.HasPrefix(line, prefix) {
				return strings.TrimPrefix(line, prefix)
			}
		case <-timer.C:
			t.Fatalf("timeout waiting for %q; stdout=%q stderr=%q", prefix, p.stdout.String(), p.stderr.String())
		}
	}
}

func (p *proc) waitExit(t *testing.T, timeout time.Duration) int {
	t.Helper()
	var code int
	p.once.Do(func() {
		select {
		case err := <-p.done:
			code = exitCode(err)
		case <-time.After(timeout):
			_ = p.cmd.Process.Kill()
			<-p.done
			t.Errorf("process %d did not exit within %s", p.cmd.Process.Pid, timeout)
			code = -1
		}
	})
	return code
}

func (p *proc) stop(t *testing.T) int {
	t.Helper()
	var code int
	p.once.Do(func() {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case err := <-p.done:
			code = exitCode(err)
		case <-time.After(10 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
			t.Errorf("process %d did not exit within 10s after SIGTERM", p.cmd.Process.Pid)
			code = -1
		}
	})
	return code
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func writeServiceConfig(t *testing.T, dir string, wsPort, mgmtPort int, keyPath string, peers []string) string {
	t.Helper()
	cfg := map[string]any{
		"listen":            fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", wsPort),
		"announce":          "/dns/relay.example.com/tcp/443/tls/ws",
		"key_file":          keyPath,
		"management_listen": fmt.Sprintf("127.0.0.1:%d", mgmtPort),
		"allowed_peers":     peers,
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, fmt.Sprintf("relay-%d.json", mgmtPort))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func waitHealthz(t *testing.T, port int, wantPeer string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", port)
	for time.Now().Before(deadline) {
		client := &http.Client{Timeout: time.Second}
		resp, err := client.Get(url)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				var payload struct {
					Status string `json:"status"`
					PeerID string `json:"peer_id"`
				}
				if json.Unmarshal(body, &payload) == nil && payload.Status == "ok" && payload.PeerID == wantPeer {
					return
				}
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("healthz on port %d did not report peer %s within 10s", port, wantPeer)
}

func keygenIdentity(t *testing.T, bin, dir, name string) (string, string, []byte) {
	t.Helper()
	keyPath := filepath.Join(dir, name+".key")
	res := runCLI(t, bin, "keygen", "-key", keyPath)
	if res.code != 0 {
		t.Fatalf("keygen %s exit = %d stderr=%q", name, res.code, res.stderr)
	}
	id := strings.TrimSpace(res.stdout)
	data, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read %s key: %v", name, err)
	}
	return keyPath, id, data
}

func assertEmptyDir(t *testing.T, dir, label string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s dir %s: %v", label, dir, err)
	}
	if len(entries) != 0 {
		t.Fatalf("%s dir %s is not empty: %v", label, dir, entries)
	}
}

func probeEnvWithBogusProxies() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		key := strings.SplitN(kv, "=", 2)[0]
		switch strings.ToUpper(key) {
		case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
			continue
		}
		env = append(env, kv)
	}
	env = append(env,
		"HTTP_PROXY=http://127.0.0.1:1",
		"http_proxy=http://127.0.0.1:1",
		"HTTPS_PROXY=http://127.0.0.1:1",
		"https_proxy=http://127.0.0.1:1",
		"ALL_PROXY=socks5://127.0.0.1:1",
		"all_proxy=socks5://127.0.0.1:1",
	)
	return env
}

func parseAllJSONLines(t *testing.T, stdout, label string) []map[string]any {
	t.Helper()
	out := []map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil {
			t.Fatalf("%s stdout line is not JSON: %q: %v", label, line, err)
		}
		out = append(out, obj)
	}
	if len(out) == 0 {
		t.Fatalf("%s stdout has no JSON lines", label)
	}
	return out
}

func lastJSONResult(t *testing.T, stdout, label string) map[string]any {
	t.Helper()
	lines := parseAllJSONLines(t, stdout, label)
	return lines[len(lines)-1]
}

func serviceMetrics(t *testing.T, port int) map[string]int64 {
	t.Helper()
	url := fmt.Sprintf("http://127.0.0.1:%d/metrics", port)
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("get metrics: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read metrics: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d body=%q", resp.StatusCode, body)
	}
	out := map[string]int64{}
	for _, line := range strings.Split(string(body), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		var value int64
		if _, err := fmt.Sscan(fields[1], &value); err != nil {
			continue
		}
		out[fields[0]] = value
	}
	return out
}
