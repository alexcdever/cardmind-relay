package release_test

import (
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
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  strings.Builder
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

type serviceProc struct {
	cmd      *exec.Cmd
	stdout   *lockedBuffer
	stderr   *lockedBuffer
	done     chan error
	stopOnce sync.Once
	code     int
	workDir  string
	tmpDir   string
}

func startServiceProc(t *testing.T, bin, configPath string) *serviceProc {
	t.Helper()
	p := &serviceProc{
		stdout:  &lockedBuffer{},
		stderr:  &lockedBuffer{},
		done:    make(chan error, 1),
		workDir: t.TempDir(),
		tmpDir:  t.TempDir(),
	}
	p.cmd = exec.Command(bin, "serve", "-config", configPath)
	p.cmd.Dir = p.workDir
	p.cmd.Env = envWith(testEnv(), map[string]string{"TMPDIR": p.tmpDir})
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	p.cmd.Stdout = p.stdout
	p.cmd.Stderr = p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start service: %v", err)
	}
	go func() { p.done <- p.cmd.Wait() }()
	t.Cleanup(func() { p.stop(t) })
	return p
}

func (p *serviceProc) stop(t *testing.T) int {
	t.Helper()
	p.stopOnce.Do(func() {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case err := <-p.done:
			p.code = exitCodeOf(err)
		case <-time.After(10 * time.Second):
			if p.cmd.Process != nil {
				_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
			}
			<-p.done
			t.Errorf("service did not exit within 10s after SIGTERM")
			p.code = -1
		}
	})
	return p.code
}

func exitCodeOf(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return -1
}

func waitServiceHealthz(t *testing.T, p *serviceProc, port int, wantPeer string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	url := fmt.Sprintf("http://127.0.0.1:%d/healthz", port)
	client := &http.Client{Timeout: time.Second}
	var last string
	for time.Now().Before(deadline) {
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
				last = fmt.Sprintf("body=%q", body)
			} else {
				last = fmt.Sprintf("status=%d body=%q", resp.StatusCode, body)
			}
		} else {
			last = err.Error()
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("healthz on port %d did not report peer %s within %s: %s; service stdout=%q stderr=%q",
		port, wantPeer, timeout, last, p.stdout.String(), p.stderr.String())
}

func fetchHTTP(t *testing.T, url string) (int, string, http.Header) {
	t.Helper()
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read %s: %v", url, err)
	}
	return resp.StatusCode, string(body), resp.Header
}

func parseMetricLines(body string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(body, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.HasPrefix(fields[0], "#") {
			continue
		}
		out[fields[0]] = fields[1]
	}
	return out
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

func freeLoopbackPorts(t *testing.T) (int, int) {
	t.Helper()
	first := freeLoopbackPort(t)
	second := freeLoopbackPort(t)
	for second == first {
		second = freeLoopbackPort(t)
	}
	return first, second
}

func assertPortReusable(t *testing.T, port int) {
	t.Helper()
	var lastErr error
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err == nil {
			_ = ln.Close()
			return
		}
		lastErr = err
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("port %d was not released after service exit: %v", port, lastErr)
}

func runServiceExpectFailClosed(t *testing.T, bin, configPath string) cmdResult {
	t.Helper()
	res := runCmd(t, repoRoot(t), testEnv(), 10*time.Second, bin, "serve", "-config", configPath)
	if res.code == 0 {
		t.Fatalf("serve unexpectedly accepted config %s; stdout=%q stderr=%q", configPath, res.stdout, res.stderr)
	}
	if strings.Contains(res.stdout, "peer_id=") || strings.TrimSpace(res.stdout) != "" {
		t.Fatalf("fail-closed serve printed stdout: %q", res.stdout)
	}
	if strings.TrimSpace(res.stderr) == "" {
		t.Fatal("fail-closed serve wrote no stderr diagnostic")
	}
	return res
}

func writePrivateJSONConfig(t *testing.T, dir, name string, cfg map[string]any) string {
	t.Helper()
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	data = append(data, '\n')
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatalf("chmod config: %v", err)
	}
	return path
}

func loadTemplateConfigMap(t *testing.T, releaseDir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(releaseDir, "config", "relay.example.json"))
	if err != nil {
		t.Fatalf("read package config template: %v", err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("parse package config template: %v", err)
	}
	return cfg
}

func generateNativeIdentity(t *testing.T, bin, keyPath string) (string, []byte) {
	t.Helper()
	parent := filepath.Dir(keyPath)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatalf("mkdir private dir: %v", err)
	}
	if err := os.Chmod(parent, 0o700); err != nil {
		t.Fatalf("chmod private dir: %v", err)
	}
	args := []string{"init", "-key", keyPath}
	if filepath.Base(bin) == "relay-probe" {
		args = []string{"keygen", "-key", keyPath}
	}
	res := runCmd(t, repoRoot(t), testEnv(), cmdTimeout, bin, args...)
	if res.code != 0 {
		t.Fatalf("%s %v exit = %d stderr=%q", bin, args, res.code, res.stderr)
	}
	lines := strings.Split(strings.TrimSpace(res.stdout), "\n")
	if len(lines) != 1 || strings.TrimSpace(lines[0]) == "" {
		t.Fatalf("identity stdout must be one public PeerID line: %q", res.stdout)
	}
	id := strings.TrimSpace(lines[0])
	keyData, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read generated key: %v", err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatalf("stat generated key: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("generated key mode = %o, want 0600", info.Mode().Perm())
	}
	dirInfo, err := os.Stat(parent)
	if err != nil {
		t.Fatalf("stat private dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("private dir mode = %o, want 0700", dirInfo.Mode().Perm())
	}
	return id, keyData
}

func assertNoKeyMaterial(t *testing.T, keyData []byte, outputs ...string) {
	t.Helper()
	needles := [][]byte{
		keyData,
		[]byte(hex.EncodeToString(keyData)),
		[]byte(base64.StdEncoding.EncodeToString(keyData)),
	}
	for _, out := range outputs {
		for _, needle := range needles {
			if len(needle) > 0 && strings.Contains(out, string(needle)) {
				t.Fatal("output leaked private key material")
			}
		}
	}
}

func findUnitValue(t *testing.T, content, key string) []string {
	t.Helper()
	var values []string
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if !strings.HasPrefix(line, key+"=") {
			continue
		}
		values = append(values, strings.TrimSpace(strings.TrimPrefix(line, key+"=")))
	}
	return values
}

func requireSingleUnitValue(t *testing.T, content, key string) string {
	t.Helper()
	values := findUnitValue(t, content, key)
	if len(values) != 1 {
		t.Fatalf("unit directive %s has %d values (%v), want exactly 1", key, len(values), values)
	}
	return values[0]
}

func parseSystemdBytes(t *testing.T, raw string) int64 {
	t.Helper()
	s := strings.TrimSpace(raw)
	multiplier := int64(1)
	suffixes := []struct {
		suffix string
		mult   int64
	}{
		{"GiB", 1 << 30}, {"MiB", 1 << 20}, {"KiB", 1 << 10},
		{"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10},
	}
	for _, suffix := range suffixes {
		if strings.HasSuffix(s, suffix.suffix) {
			multiplier = suffix.mult
			s = strings.TrimSuffix(s, suffix.suffix)
			break
		}
	}
	value, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil || value <= 0 {
		t.Fatalf("invalid systemd size %q", raw)
	}
	return value * multiplier
}

func TestSystemdUnitTemplateStatic(t *testing.T) {
	releaseDir := sharedRelease(t)
	pkgPath := filepath.Join(releaseDir, "deploy", "systemd", "cardmind-relay-go.service")
	repoPath := filepath.Join(repoRoot(t), "deploy", "go", "systemd", "cardmind-relay-go.service")
	pkgData, err := os.ReadFile(pkgPath)
	if err != nil {
		t.Fatalf("read packaged unit: %v", err)
	}
	repoData, err := os.ReadFile(repoPath)
	if err != nil {
		t.Fatalf("read repo unit: %v", err)
	}
	if string(pkgData) != string(repoData) {
		t.Fatal("packaged systemd unit differs from repo template")
	}
	unit := string(pkgData)
	for _, section := range []string{"[Unit]", "[Service]", "[Install]"} {
		if !strings.Contains(unit, section) {
			t.Fatalf("unit missing section %s", section)
		}
	}
	if desc := requireSingleUnitValue(t, unit, "Description"); !strings.Contains(desc, "cardmind-relay-go") {
		t.Fatalf("Description = %q, want cardmind-relay-go", desc)
	}
	if after := requireSingleUnitValue(t, unit, "After"); !strings.Contains(after, "network-online.target") {
		t.Fatalf("After = %q, want network-online.target", after)
	}
	if wants := requireSingleUnitValue(t, unit, "Wants"); !strings.Contains(wants, "network-online.target") {
		t.Fatalf("Wants = %q, want network-online.target", wants)
	}
	if typ := requireSingleUnitValue(t, unit, "Type"); typ != "simple" {
		t.Fatalf("Type = %q, want simple", typ)
	}
	if user := requireSingleUnitValue(t, unit, "User"); user != "cardmind-relay" {
		t.Fatalf("User = %q, want cardmind-relay", user)
	}
	if group := requireSingleUnitValue(t, unit, "Group"); group != "cardmind-relay" {
		t.Fatalf("Group = %q, want cardmind-relay", group)
	}
	wantExec := "/usr/local/lib/cardmind-relay-go/current/cardmind-relay serve -config /etc/cardmind-relay-go/relay.json"
	if execStart := requireSingleUnitValue(t, unit, "ExecStart"); execStart != wantExec {
		t.Fatalf("ExecStart = %q, want %q", execStart, wantExec)
	}
	if envFile := requireSingleUnitValue(t, unit, "EnvironmentFile"); envFile != "/etc/cardmind-relay-go/license.env" {
		t.Fatalf("EnvironmentFile = %q", envFile)
	}
	envValues := findUnitValue(t, unit, "Environment")
	envJoined := strings.Join(envValues, "\n")
	if !strings.Contains(envJoined, "GOMEMLIMIT=48MiB") {
		t.Fatalf("Environment missing GOMEMLIMIT=48MiB: %v", envValues)
	}
	if !strings.Contains(envJoined, "GOMAXPROCS=1") {
		t.Fatalf("Environment missing GOMAXPROCS=1: %v", envValues)
	}
	memoryMax := parseSystemdBytes(t, requireSingleUnitValue(t, unit, "MemoryMax"))
	memoryHigh := parseSystemdBytes(t, requireSingleUnitValue(t, unit, "MemoryHigh"))
	if memoryMax > 128<<20 {
		t.Fatalf("MemoryMax=%d exceeds safe headroom budget", memoryMax)
	}
	if memoryHigh >= memoryMax {
		t.Fatalf("MemoryHigh=%d must be below MemoryMax=%d", memoryHigh, memoryMax)
	}
	if memoryMax >= 320<<20 {
		t.Fatalf("MemoryMax=%d must fit in ~320MiB headroom", memoryMax)
	}
	if 48<<20 > memoryMax {
		t.Fatalf("GOMEMLIMIT 48MiB exceeds MemoryMax=%d", memoryMax)
	}
	limitNOFILE, err := strconv.ParseInt(requireSingleUnitValue(t, unit, "LimitNOFILE"), 10, 64)
	if err != nil || limitNOFILE < 1024 {
		t.Fatalf("LimitNOFILE invalid: %v", err)
	}
	tasksMax, err := strconv.ParseInt(requireSingleUnitValue(t, unit, "TasksMax"), 10, 64)
	if err != nil || tasksMax < 32 {
		t.Fatalf("TasksMax invalid: %v", err)
	}
	if core := requireSingleUnitValue(t, unit, "LimitCORE"); core != "0" {
		t.Fatalf("LimitCORE = %q, want 0", core)
	}
	if capSet := requireSingleUnitValue(t, unit, "CapabilityBoundingSet"); capSet != "" {
		t.Fatalf("CapabilityBoundingSet = %q, want empty", capSet)
	}
	if amb := requireSingleUnitValue(t, unit, "AmbientCapabilities"); amb != "" {
		t.Fatalf("AmbientCapabilities = %q, want empty", amb)
	}
	if got := requireSingleUnitValue(t, unit, "NoNewPrivileges"); got != "true" {
		t.Fatalf("NoNewPrivileges = %q", got)
	}
	if got := requireSingleUnitValue(t, unit, "ProtectSystem"); got != "strict" {
		t.Fatalf("ProtectSystem = %q", got)
	}
	if got := requireSingleUnitValue(t, unit, "ProtectHome"); got != "true" {
		t.Fatalf("ProtectHome = %q", got)
	}
	if got := requireSingleUnitValue(t, unit, "PrivateTmp"); got != "true" {
		t.Fatalf("PrivateTmp = %q", got)
	}
	if got := requireSingleUnitValue(t, unit, "UMask"); got != "0077" {
		t.Fatalf("UMask = %q", got)
	}
	readOnly := requireSingleUnitValue(t, unit, "ReadOnlyPaths")
	for _, want := range []string{"/etc/cardmind-relay-go", "/var/lib/cardmind-relay-go"} {
		if !strings.Contains(readOnly, want) {
			t.Fatalf("ReadOnlyPaths = %q missing %s", readOnly, want)
		}
	}
	if got := requireSingleUnitValue(t, unit, "KillSignal"); got != "SIGTERM" {
		t.Fatalf("KillSignal = %q", got)
	}
	if got := requireSingleUnitValue(t, unit, "TimeoutStopSec"); got != "10" {
		t.Fatalf("TimeoutStopSec = %q", got)
	}
	if got := requireSingleUnitValue(t, unit, "Restart"); got != "on-failure" {
		t.Fatalf("Restart = %q", got)
	}
	if got := requireSingleUnitValue(t, unit, "RestartSec"); got != "5" {
		t.Fatalf("RestartSec = %q", got)
	}
	for _, forbidden := range []string{"User=root", "Group=root", "CAP_NET_BIND_SERVICE", "CAP_", "0.0.0.0", "--config", "relay.toml"} {
		if strings.Contains(unit, forbidden) {
			t.Fatalf("unit contains forbidden directive/text %q", forbidden)
		}
	}
	for _, note := range []string{"957", "320", "24"} {
		if !strings.Contains(unit, note) {
			t.Fatalf("unit comment missing resource budget note %q", note)
		}
	}
}

func TestTemplateConfigFailsClosedUnfilledAndInvalid(t *testing.T) {
	releaseDir := sharedRelease(t)
	svcBin := serviceBinary(t)
	templatePath := filepath.Join(releaseDir, "config", "relay.example.json")
	res := runServiceExpectFailClosed(t, svcBin, templatePath)
	if !strings.Contains(res.stderr, "serve:") || !strings.Contains(res.stderr, "allowed_peers") {
		t.Fatalf("unfilled template must fail on invalid allowed_peers placeholder: %q", res.stderr)
	}

	privateDir := t.TempDir()
	if err := os.Chmod(privateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	relayID, relayKey := generateNativeIdentity(t, svcBin, filepath.Join(privateDir, "identity.key"))
	if relayID == "" || len(relayKey) == 0 {
		t.Fatal("generated relay identity is empty")
	}
	probeBin := probeBinary(t)
	peerA, _ := generateNativeIdentity(t, probeBin, filepath.Join(privateDir, "a.key"))
	peerB, _ := generateNativeIdentity(t, probeBin, filepath.Join(privateDir, "b.key"))
	cfgDir := t.TempDir()
	if err := os.Chmod(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wsPort, mgmtPort := freeLoopbackPorts(t)
	baseCfg := func() map[string]any {
		cfg := loadTemplateConfigMap(t, releaseDir)
		cfg["listen"] = fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", wsPort)
		cfg["management_listen"] = fmt.Sprintf("127.0.0.1:%d", mgmtPort)
		cfg["key_file"] = filepath.Join(privateDir, "identity.key")
		cfg["allowed_peers"] = []string{peerA, peerB}
		return cfg
	}

	emptyPeers := baseCfg()
	emptyPeers["allowed_peers"] = []string{}
	res = runServiceExpectFailClosed(t, svcBin, writePrivateJSONConfig(t, cfgDir, "empty-peers.json", emptyPeers))
	if !strings.Contains(res.stderr, "allowed_peers") {
		t.Fatalf("empty allowed_peers error not specific: %q", res.stderr)
	}

	missingKey := baseCfg()
	missingKey["key_file"] = filepath.Join(cfgDir, "missing", "identity.key")
	res = runServiceExpectFailClosed(t, svcBin, writePrivateJSONConfig(t, cfgDir, "missing-key.json", missingKey))
	if !strings.Contains(res.stderr, "identity") && !strings.Contains(res.stderr, "config") {
		t.Fatalf("missing key error not diagnostic: %q", res.stderr)
	}

	nonLoopbackMgmt := baseCfg()
	nonLoopbackMgmt["management_listen"] = fmt.Sprintf("0.0.0.0:%d", mgmtPort)
	res = runServiceExpectFailClosed(t, svcBin, writePrivateJSONConfig(t, cfgDir, "nonloopback-mgmt.json", nonLoopbackMgmt))
	if !strings.Contains(res.stderr, "management") {
		t.Fatalf("non-loopback management error not specific: %q", res.stderr)
	}

	nonLoopbackListen := baseCfg()
	nonLoopbackListen["listen"] = fmt.Sprintf("/ip4/0.0.0.0/tcp/%d/ws", wsPort)
	res = runServiceExpectFailClosed(t, svcBin, writePrivateJSONConfig(t, cfgDir, "nonloopback-listen.json", nonLoopbackListen))
	if !strings.Contains(res.stderr, "loopback") {
		t.Fatalf("non-loopback listen error not specific: %q", res.stderr)
	}

	corruptDir := filepath.Join(privateDir, "corrupt")
	if err := os.Mkdir(corruptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(corruptDir, 0o700); err != nil {
		t.Fatal(err)
	}
	corruptKeyPath := filepath.Join(corruptDir, "identity.key")
	corruptKey := append([]byte(nil), relayKey...)
	corruptKey[len(corruptKey)-1] ^= 0x01
	if err := os.WriteFile(corruptKeyPath, corruptKey, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(corruptKeyPath, 0o600); err != nil {
		t.Fatal(err)
	}
	corruptKeyCfg := baseCfg()
	corruptKeyCfg["key_file"] = corruptKeyPath
	res = runServiceExpectFailClosed(t, svcBin, writePrivateJSONConfig(t, cfgDir, "corrupt-key.json", corruptKeyCfg))
	assertNoKeyMaterial(t, relayKey, res.stdout, res.stderr)
	assertNoKeyMaterial(t, corruptKey, res.stdout, res.stderr)
}

func TestTemplateConfigFilledStartsServiceHealthMetricsAndRestart(t *testing.T) {
	releaseDir := sharedRelease(t)
	templateCfg := parseReleaseConfig(t, filepath.Join(releaseDir, "config", "relay.example.json"))
	if templateCfg.Listen != "/ip4/127.0.0.1/tcp/3341/ws" || templateCfg.ManagementListen != "127.0.0.1:9092" {
		t.Fatalf("template production listen/management mismatch: %+v", templateCfg)
	}
	svcBin := serviceBinary(t)
	probeBin := probeBinary(t)
	privateDir := t.TempDir()
	if err := os.Chmod(privateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	relayID, relayKey := generateNativeIdentity(t, svcBin, filepath.Join(privateDir, "identity.key"))
	peerA, _ := generateNativeIdentity(t, probeBin, filepath.Join(privateDir, "a.key"))
	peerB, _ := generateNativeIdentity(t, probeBin, filepath.Join(privateDir, "b.key"))
	if relayID == peerA || relayID == peerB || peerA == peerB {
		t.Fatal("generated peer IDs must be distinct")
	}

	cfgDir := t.TempDir()
	if err := os.Chmod(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wsPort, mgmtPort := freeLoopbackPorts(t)
	cfg := loadTemplateConfigMap(t, releaseDir)
	cfg["listen"] = fmt.Sprintf("/ip4/127.0.0.1/tcp/%d/ws", wsPort)
	cfg["management_listen"] = fmt.Sprintf("127.0.0.1:%d", mgmtPort)
	cfg["key_file"] = filepath.Join(privateDir, "identity.key")
	cfg["allowed_peers"] = []string{peerA, peerB}
	cfgPath := writePrivateJSONConfig(t, cfgDir, "relay.json", cfg)

	proc := startServiceProc(t, svcBin, cfgPath)
	waitServiceHealthz(t, proc, mgmtPort, relayID, 10*time.Second)
	healthURL := fmt.Sprintf("http://127.0.0.1:%d/healthz", mgmtPort)
	healthBody := func() string {
		status, body, header := fetchHTTP(t, healthURL)
		if status != http.StatusOK {
			t.Fatalf("healthz status = %d body=%q", status, body)
		}
		if !strings.Contains(strings.ToLower(header.Get("Content-Type")), "application/json") {
			t.Fatalf("healthz Content-Type = %q", header.Get("Content-Type"))
		}
		var payload struct {
			Status string `json:"status"`
			PeerID string `json:"peer_id"`
		}
		if err := json.Unmarshal([]byte(body), &payload); err != nil {
			t.Fatalf("healthz JSON invalid: %v body=%q", err, body)
		}
		if payload.Status != "ok" || payload.PeerID != relayID {
			t.Fatalf("healthz payload = %+v, want status ok peer %s", payload, relayID)
		}
		return body
	}
	firstHealth := healthBody()
	time.Sleep(150 * time.Millisecond)
	if secondHealth := healthBody(); secondHealth != firstHealth {
		t.Fatalf("healthz response changed: %q -> %q", firstHealth, secondHealth)
	}

	metricsURL := fmt.Sprintf("http://127.0.0.1:%d/metrics", mgmtPort)
	status, metricsBody, header := fetchHTTP(t, metricsURL)
	if status != http.StatusOK {
		t.Fatalf("metrics status = %d body=%q", status, metricsBody)
	}
	if !strings.Contains(header.Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics Content-Type = %q", header.Get("Content-Type"))
	}
	metrics := parseMetricLines(metricsBody)
	wantValues := map[string]string{
		"cardmind_relay_active":                                      "1",
		"cardmind_relay_reservations_total":                          "0",
		"cardmind_relay_reservations_rejected_total":                 "0",
		"cardmind_relay_reservations_active":                         "0",
		"cardmind_relay_forwarded_connections_total":                 "0",
		"cardmind_relay_forwarded_connections_rejected_total":        "0",
		"cardmind_relay_forwarded_circuits_active":                   "0",
		"cardmind_relay_forwarded_bytes_total":                       "0",
		"cardmind_relay_forwarded_bytes_source_to_destination_total": "0",
		"cardmind_relay_forwarded_bytes_destination_to_source_total": "0",
		"cardmind_relay_limit_reservations":                          "16",
		"cardmind_relay_limit_circuits_per_peer":                     "2",
		"cardmind_relay_limit_circuit_duration_seconds":              "300",
		"cardmind_relay_limit_circuit_bytes":                         "1048576",
		"cardmind_relay_limit_buffer_size":                           "2048",
		"cardmind_relay_limit_max_streams":                           "64",
		"cardmind_relay_limit_max_connections":                       "32",
		"cardmind_relay_limit_max_memory_bytes":                      "33554432",
	}
	for key, want := range wantValues {
		if got, ok := metrics[key]; !ok || got != want {
			t.Fatalf("metric %s = %q (present=%v), want %q; all=%v", key, got, ok, want, metrics)
		}
	}

	if code := proc.stop(t); code != 0 {
		t.Fatalf("SIGTERM exit code = %d, want 0; stdout=%q stderr=%q", code, proc.stdout.String(), proc.stderr.String())
	}
	if !strings.Contains(proc.stdout.String(), "peer_id="+relayID) {
		t.Fatalf("service stdout missing peer_id=%s: %q", relayID, proc.stdout.String())
	}
	assertNoKeyMaterial(t, relayKey, proc.stdout.String(), proc.stderr.String(), string(mustReadFile(t, cfgPath)))
	assertPortReusable(t, wsPort)
	assertPortReusable(t, mgmtPort)
	for _, dir := range []string{proc.workDir, proc.tmpDir} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read service dir: %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("service wrote files into %s: %v", dir, entries)
		}
	}

	restarted := startServiceProc(t, svcBin, cfgPath)
	waitServiceHealthz(t, restarted, mgmtPort, relayID, 10*time.Second)
	if got := healthBodyAfterRestart(t, mgmtPort, relayID); got != firstHealth {
		t.Fatalf("restarted healthz response = %q, want %q", got, firstHealth)
	}
	if code := restarted.stop(t); code != 0 {
		t.Fatalf("restarted SIGTERM exit code = %d, want 0", code)
	}
	assertPortReusable(t, wsPort)
	assertPortReusable(t, mgmtPort)
}

func mustReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

func healthBodyAfterRestart(t *testing.T, port int, wantPeer string) string {
	t.Helper()
	status, body, _ := fetchHTTP(t, fmt.Sprintf("http://127.0.0.1:%d/healthz", port))
	if status != http.StatusOK {
		t.Fatalf("restarted healthz status = %d body=%q", status, body)
	}
	var payload struct {
		Status string `json:"status"`
		PeerID string `json:"peer_id"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("restarted healthz JSON invalid: %v body=%q", err, body)
	}
	if payload.Status != "ok" || payload.PeerID != wantPeer {
		t.Fatalf("restarted healthz payload = %+v, want peer %s", payload, wantPeer)
	}
	return body
}
