package relay_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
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
	buildOnce sync.Once
	buildDir  string
	buildPath string
	buildErr  error
	buildOut  []byte
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root, err := filepath.Abs(filepath.Join(wd, "..", ".."))
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}
	return root
}

func relayBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		root, err := filepath.Abs(filepath.Join(mustGetwd(), "..", ".."))
		if err != nil {
			buildErr = err
			return
		}
		buildDir, err = os.MkdirTemp("", "cardmind-relay-bin-*")
		if err != nil {
			buildErr = err
			return
		}
		buildPath = filepath.Join(buildDir, "cardmind-relay")
		cmd := exec.Command("go", "build", "-o", buildPath, "./cmd/cardmind-relay")
		cmd.Dir = root
		buildOut, buildErr = cmd.CombinedOutput()
		if buildErr != nil {
			buildErr = fmt.Errorf("%w: %s", buildErr, buildOut)
		}
	})
	if buildErr != nil {
		t.Fatalf("build relay binary: %v", buildErr)
	}
	if buildPath == "" {
		t.Fatal("build relay binary: empty path")
	}
	return buildPath
}

func mustGetwd() string {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return wd
}

func cleanupBuild() {
	if buildDir != "" {
		_ = os.RemoveAll(buildDir)
	}
}

// writeIdentityFileWithMode 按调用方要求的权限写身份密钥文件。
func writeIdentityFileWithMode(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatalf("write identity file %s: %v", path, err)
	}
}

func runCLI(t *testing.T, bin string, args ...string) (string, string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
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
	return stdout.String(), stderr.String(), code
}

type lineStream struct {
	lines chan string
	done  chan struct{}
	mu    sync.Mutex
	buf   bytes.Buffer
}

func (s *lineStream) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *lineStream) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

type serveProc struct {
	cmd     *exec.Cmd
	lines   chan string
	stdout  *lineStream
	stderr  *lineStream
	done    chan error
	once    sync.Once
	workDir string
	tmpDir  string
}

func startServe(t *testing.T, bin, configPath string) *serveProc {
	t.Helper()
	p := &serveProc{
		lines:  make(chan string, 64),
		stdout: &lineStream{},
		stderr: &lineStream{},
		done:   make(chan error, 1),
	}
	p.workDir = t.TempDir()
	p.tmpDir = t.TempDir()
	p.cmd = exec.Command(bin, "serve", "-config", configPath)
	p.cmd.Dir = p.workDir
	p.cmd.Env = append(os.Environ(), "TMPDIR="+p.tmpDir)
	pr, pw := io.Pipe()
	p.cmd.Stdout = pw
	p.cmd.Stderr = p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start serve: %v", err)
	}
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			line := sc.Text()
			p.stdout.Write([]byte(line + "\n"))
			select {
			case p.lines <- line:
			default:
			}
		}
		_ = pr.Close()
	}()
	go func() {
		p.done <- p.cmd.Wait()
		_ = pw.Close()
	}()
	t.Cleanup(func() { p.stop(t) })
	return p
}

func (p *serveProc) waitLine(t *testing.T, prefix string, timeout time.Duration) string {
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
			t.Fatalf("timeout waiting for line %q; stdout=%q stderr=%q", prefix, p.stdout.String(), p.stderr.String())
		}
	}
}

func (p *serveProc) stop(t *testing.T) int {
	t.Helper()
	code := p.stopCode(t)
	return code
}

func (p *serveProc) stopCode(t *testing.T) int {
	t.Helper()
	var code int
	p.once.Do(func() {
		if p.cmd.Process != nil {
			_ = p.cmd.Process.Signal(syscall.SIGTERM)
		}
		select {
		case err := <-p.done:
			if err == nil {
				code = 0
			} else {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) {
					code = exitErr.ExitCode()
				} else {
					code = -1
				}
			}
		case <-time.After(10 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
			t.Errorf("serve did not exit within 10s after SIGTERM")
			code = -1
		}
	})
	return code
}

func TestMain(m *testing.M) {
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		_ = os.Unsetenv(key)
	}
	code := m.Run()
	cleanupBuild()
	os.Exit(code)
}
