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
	required := []string{"Noise", "p2p-circuit", "指标", "日志", "落盘", "边界", "回环", "双异网"}
	for _, want := range required {
		if !strings.Contains(text, want) {
			t.Fatalf("docs/go-relay.md missing boundary term %q", want)
		}
	}
}
