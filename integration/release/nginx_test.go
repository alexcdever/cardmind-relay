package release_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func stripNginxComments(content string) string {
	var out []string
	for _, raw := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(raw), "#") {
			continue
		}
		out = append(out, raw)
	}
	return strings.Join(out, "\n")
}

func readReleaseAndRepoFile(t *testing.T, releaseDir, rel string) (string, string) {
	t.Helper()
	pkgData, err := os.ReadFile(filepath.Join(releaseDir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read packaged %s: %v", rel, err)
	}
	repoRel := strings.TrimPrefix(rel, "deploy/")
	repoData, err := os.ReadFile(filepath.Join(repoRoot(t), "deploy", "go", filepath.FromSlash(repoRel)))
	if err != nil {
		t.Fatalf("read repo template %s: %v", repoRel, err)
	}
	if string(pkgData) != string(repoData) {
		t.Fatalf("packaged %s differs from repo template", rel)
	}
	return string(pkgData), string(repoData)
}

func TestNginxTemplatesStatic(t *testing.T) {
	releaseDir := sharedRelease(t)
	mapRaw, _ := readReleaseAndRepoFile(t, releaseDir, "deploy/nginx/cardmind-relay-go-map.conf")
	serverRaw, _ := readReleaseAndRepoFile(t, releaseDir, "deploy/nginx/cardmind-relay-go-server.conf")
	mapCode := stripNginxComments(mapRaw)
	serverCode := stripNginxComments(serverRaw)

	for label, code := range map[string]string{"map": mapCode, "server": serverCode} {
		for _, forbidden := range []string{"/healthz", "/metrics", "/relay", "/session/"} {
			if strings.Contains(code, forbidden) {
				t.Fatalf("%s nginx template contains forbidden token %q", label, forbidden)
			}
		}
	}
	for _, forbidden := range []string{"9092", "/session"} {
		if strings.Contains(mapCode, forbidden) {
			t.Fatalf("map template contains session/management token %q", forbidden)
		}
	}

	if strings.Contains(mapCode, "location") || strings.Contains(mapCode, "proxy_pass") {
		t.Fatalf("map template must stay in http scope without location/proxy_pass:\n%s", mapCode)
	}
	for _, line := range strings.Split(mapCode, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "server") || strings.Contains(trimmed, "server_name") || strings.Contains(trimmed, "server {") {
			t.Fatalf("map template contains server directive: %q", trimmed)
		}
	}
	for _, needle := range []string{
		"map $http_upgrade",
		"map $http_connection",
		"map $http_host",
		"map \"$request_method:$uri:$request_uri:$server_protocol:",
		"$cardmind_relay_go_ws",
		"websocket",
		"upgrade",
		"HTTP/1.1",
		"GET:/:/:HTTP/1.1:1:1:1",
	} {
		if !strings.Contains(mapCode, needle) {
			t.Fatalf("map template missing %q:\n%s", needle, mapCode)
		}
	}
	if got := strings.Count(mapCode, "map "); got < 4 {
		t.Fatalf("map template has %d map directives, want at least 4", got)
	}
	for _, note := range []string{"http {", "HTTP/1.1", "exact"} {
		if !strings.Contains(mapRaw, note) {
			t.Fatalf("map template comments missing scope/selector note %q", note)
		}
	}
	for _, forbidden := range []string{"server_name", "ssl_certificate", "listen ", "proxy_set_header"} {
		if strings.Contains(mapCode, forbidden) {
			t.Fatalf("map template contains server-scope directive %q", forbidden)
		}
	}

	if strings.Contains(serverCode, "server_name") || strings.Contains(serverCode, "ssl_certificate") || strings.Contains(serverCode, "listen ") {
		t.Fatalf("server snippet must not define a server/certificate/listener:\n%s", serverCode)
	}
	if got := strings.Count(serverCode, "location "); got != 2 {
		t.Fatalf("server snippet must define exactly two locations, got %d:\n%s", got, serverCode)
	}
	if got := strings.Count(serverCode, "proxy_pass "); got != 2 {
		t.Fatalf("server snippet must have exactly two proxy_pass directives, got %d:\n%s", got, serverCode)
	}
	for _, needle := range []string{
		"error_page 418 = @cardmind_relay_go_ws;",
		"if ($cardmind_relay_go_ws) {",
		"return 418;",
		"location @cardmind_relay_go_ws {",
		"location = /session {",
		"proxy_pass http://127.0.0.1:3341;",
		"proxy_pass http://127.0.0.1:9092;",
		"proxy_http_version 1.1;",
		"proxy_set_header Host $host;",
		"proxy_set_header Upgrade $http_upgrade;",
		"proxy_set_header Connection \"upgrade\";",
		"proxy_set_header X-Real-IP $remote_addr;",
		"proxy_set_header X-Forwarded-Proto $scheme;",
		"proxy_connect_timeout 5s;",
		"proxy_send_timeout 3600s;",
		"proxy_read_timeout 3600s;",
		"proxy_send_timeout 15s;",
		"proxy_read_timeout 15s;",
		"proxy_buffering off;",
		"proxy_request_buffering off;",
		"proxy_cache off;",
		"access_log off;",
	} {
		if !strings.Contains(serverCode, needle) {
			t.Fatalf("server snippet missing %q:\n%s", needle, serverCode)
		}
	}
	for _, line := range strings.Split(serverCode, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "proxy_pass ") &&
			trimmed != "proxy_pass http://127.0.0.1:3341;" &&
			trimmed != "proxy_pass http://127.0.0.1:9092;" {
			t.Fatalf("unexpected proxy_pass target: %q", trimmed)
		}
		if strings.HasPrefix(trimmed, "location ") &&
			trimmed != "location @cardmind_relay_go_ws {" &&
			trimmed != "location = /session {" {
			t.Fatalf("unexpected location block: %q", trimmed)
		}
		if strings.HasPrefix(trimmed, "error_page ") && trimmed != "error_page 418 = @cardmind_relay_go_ws;" {
			t.Fatalf("unexpected error_page directive: %q", trimmed)
		}
	}
	for _, note := range []string{"error_page 418", "existing", "include", "original path", "/session"} {
		if !strings.Contains(serverRaw, note) {
			t.Fatalf("server snippet comments missing integration/error_page note %q", note)
		}
	}
}

func TestExistingEquivalentWSSProxyTestReferenced(t *testing.T) {
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "integration", "probe", "wss_proxy_test.go"))
	if err != nil {
		t.Fatalf("existing equivalent WSS proxy test missing: %v", err)
	}
	text := string(data)
	for _, needle := range []string{
		"func TestWSSProxyListenReservationReadyAndTimeout",
		"GET / HTTP/1.1",
		"EqualFold(headers[\"upgrade\"], \"websocket\")",
		"hasToken(headers[\"connection\"], \"upgrade\")",
		"append(p.backendPaths, \"/\")",
	} {
		if !strings.Contains(text, needle) {
			t.Fatalf("existing WSS proxy test missing expected constraint %q", needle)
		}
	}
	probeDoc, err := os.ReadFile(filepath.Join(root, "docs", "go-relay-probe.md"))
	if err != nil {
		t.Fatalf("read probe doc: %v", err)
	}
	for _, needle := range []string{"独立测试反代", "精确 `/`", "HTTP/1.1", "Upgrade"} {
		if !strings.Contains(string(probeDoc), needle) {
			t.Fatalf("probe doc missing equivalent proxy description %q", needle)
		}
	}
}
