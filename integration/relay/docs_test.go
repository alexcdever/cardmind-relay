package relay_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocsDescribeVerifiableBoundary(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "docs", "go-relay.md"))
	if err != nil {
		t.Fatalf("docs/go-relay.md missing: %v", err)
	}
	text := string(data)
	required := []string{
		"Noise", "p2p-circuit", "指标", "日志", "落盘", "边界", "回环", "双异网",
		"init -key", "serve -config", "allowed_peers", "GET /healthz", "GET /metrics",
		"POST `/session`", "RELAY_LICENSE_VERIFY_KEY", "RELAY_SESSION_SIGNING_KEY",
		"24h", "/cardmind/relay-auth/1.0.0", "失败关闭",
		"2026-12-18", "1a2d7ae", "12D3KooW", "BXmt9", "active",
	}
	for _, want := range required {
		if !strings.Contains(text, want) {
			t.Fatalf("docs/go-relay.md missing boundary term %q", want)
		}
	}
	for _, forbidden := range []string{
		"未部署", "未验证", "Rust", "3340", "9091", "[auth]", "session_signing_key",
		"auth_service_url",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("docs/go-relay.md still contains obsolete content %q", forbidden)
		}
	}
}
