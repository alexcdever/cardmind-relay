package release_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func requireDocSubstrings(t *testing.T, label, text string, wanted []string) {
	t.Helper()
	for _, want := range wanted {
		if !strings.Contains(text, want) {
			t.Fatalf("%s missing required content %q", label, want)
		}
	}
}

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read repo file %s: %v", rel, err)
	}
	return string(data)
}

func TestDeployDocConsistencyAndBoundaries(t *testing.T) {
	releaseDir := sharedRelease(t)
	deployDoc, err := os.ReadFile(filepath.Join(releaseDir, "docs", "go-relay-deploy.md"))
	if err != nil {
		t.Fatalf("read packaged deploy doc: %v", err)
	}
	if string(deployDoc) != readRepoFile(t, "docs/go-relay-deploy.md") {
		t.Fatal("packaged docs/go-relay-deploy.md differs from repo doc")
	}
	doc := string(deployDoc)

	requireDocSubstrings(t, "docs/go-relay-deploy.md", doc, []string{
		"scripts/package-release.sh",
		"--domain",
		"relay.example.com",
		"OpenClaw",
		"备份",
		"回滚",
		"白名单撤销",
		"只交换公开 PeerID",
		"先 listen",
		"后 dial",
		"go mod verify",
		"-mod=readonly",
		"CGO_ENABLED=0",
		"-trimpath",
		"linux/amd64",
		"darwin/arm64",
		"SHA256SUMS",
		"sha256sum -c SHA256SUMS",
		"shasum -a 256 -c SHA256SUMS",
		"REVISION",
		"BUILD_INFO",
		"渲染进包内",
		"不会把真实域名写进仓库",
		"go.mod",
		"go.sum",
		"mktemp",
		"/tmp",
		"0700",
		"0600",
		"失败关闭",
		"REPLACE_WITH_PUBLIC_DOMAIN",
		"REPLACE_WITH_ALLOWED_TEST_PEER_ID",
		"/usr/local/lib/cardmind-relay-go/current/cardmind-relay",
		"/usr/local/lib/cardmind-relay-go/releases/",
		"/etc/cardmind-relay-go/relay.json",
		"/var/lib/cardmind-relay-go/identity.key",
		"/var/lib/cardmind-relay-go",
		"127.0.0.1:3341",
		"127.0.0.1:9092",
		"/ip4/127.0.0.1/tcp/3341/ws",
		"/dns/relay.example.com/tcp/443/tls/ws",
		"cardmind-relay init -key",
		"cardmind-relay serve -config",
		"serve -config /etc/cardmind-relay-go/relay.json",
		"relay-probe keygen -key",
		"relay-probe listen -key",
		"relay-probe dial -key",
		`-o "$(id -un)" -g "$(id -gn)" /var/lib/cardmind-relay-probe`,
		"-relay",
		"-peer",
		"-timeout",
		"-bytes",
		"-ca",
		"allowed_peers",
		"公开 PeerID",
		"私钥",
		"systemctl restart cardmind-relay-go.service",
		"systemctl daemon-reload",
		"systemctl enable --now cardmind-relay-go.service",
		"systemctl status",
		"journalctl",
		"useradd",
		"groupadd",
		"cardmind-relay",
		"cardmind-relay-go.service",
		"/etc/systemd/system/cardmind-relay-go.service",
		"cardmind-relay-go-map.conf",
		"cardmind-relay-go-server.conf",
		"/etc/nginx/conf.d/cardmind-relay-go-map.conf",
		"/etc/nginx/snippets/cardmind-relay-go-server.conf",
		"http {",
		"error_page 418",
		"原有 error_page",
		"nginx -t",
		"reload",
		"cp -a /etc/nginx",
		"Upgrade: websocket",
		"Connection",
		"Host",
		"HTTP/1.1",
		"exact `/`",
		"保留原始 `/`",
		"proxy_pass http://127.0.0.1:3341;",
		"proxy_http_version 1.1;",
		"access_log off",
		"/p2p-circuit",
		"limited",
		"connstate_transport",
		"connstate_security",
		"listen_addrs",
		"verified",
		"voucher_verified",
		"sent_bytes",
		"received_bytes",
		"echoed_bytes",
		"137",
		"tcp",
		"/noise",
		"p2p-circuit",
		"双异网",
		"不同网络",
		"系统 CA",
		"http://127.0.0.1:9092/healthz",
		"http://127.0.0.1:9092/metrics",
		"cardmind_relay_reservations_total",
		"cardmind_relay_reservations_active",
		"cardmind_relay_forwarded_connections_total",
		"cardmind_relay_forwarded_bytes_total",
		"cardmind_relay_forwarded_bytes_source_to_destination_total",
		"cardmind_relay_forwarded_bytes_destination_to_source_total",
		"cardmind_relay_limit_",
		"max_reservations_per_ip",
		"反向代理",
		"共享",
		"默认",
		"8",
		"libp2p",
		"匿名",
		"任意公网转发",
		"license",
		"/session",
		"RELAY_LICENSE_VERIFY_KEY",
		"RELAY_SESSION_SIGNING_KEY",
		"24h",
		"/cardmind/relay-auth/1.0.0",
		"EnvironmentFile",
		"必须创建",
		"空文件",
		"location = /session",
		"失败关闭",
		"systemctl disable --now cardmind-relay-go.service",
		"rm -f /etc/systemd/system/cardmind-relay-go.service",
		"957",
		"320",
		"24",
		"2026-12-18",
		"1a2d7ae",
		"12D3KooW",
		"BXmt9",
		"active",
	})
	for _, forbidden := range []string{
		"/Users/",
		"/home/",
		"alexc",
		"PRIVATE KEY-----",
		"-insecure",
		"-skip-verify",
		"--config",
		"relay.toml",
		"sudo install -d -m 0700 /var/lib/cardmind-relay-probe",
		"部署完成",
		"已部署",
		"未部署",
		"未验证",
		"3340",
		"9091",
		"[auth]",
		`"session_signing_key"`,
		"auth_service_url",
		legacyBuildTool(),
		legacyProtocol(),
	} {
		if strings.Contains(strings.ToLower(doc), strings.ToLower(forbidden)) {
			t.Fatalf("docs/go-relay-deploy.md contains forbidden content %q", forbidden)
		}
	}
	assertNoLegacySessionSigningKeyLine(t, "docs/go-relay-deploy.md", doc)
	assertIdempotentLicenseEnvInstall(t, "docs/go-relay-deploy.md", doc)
	for _, match := range domainishPattern.FindAllString(doc, -1) {
		if match != "relay.example.com" {
			t.Fatalf("docs/go-relay-deploy.md contains non-placeholder domain %q", match)
		}
	}

	unit := readRepoFile(t, "deploy/go/systemd/cardmind-relay-go.service")
	for _, key := range []string{
		"User", "Group", "ExecStart", "MemoryHigh", "MemoryMax", "LimitCORE",
		"LimitNOFILE", "TasksMax", "KillSignal", "TimeoutStopSec", "Restart",
		"RestartSec", "NoNewPrivileges", "ProtectSystem", "PrivateTmp", "UMask",
		"CapabilityBoundingSet", "ReadOnlyPaths", "EnvironmentFile",
	} {
		value := requireSingleUnitValue(t, unit, key)
		if value == "" {
			if !strings.Contains(doc, key+"=") {
				t.Fatalf("docs/go-relay-deploy.md does not mention matching empty unit directive %s=", key)
			}
			continue
		}
		if !strings.Contains(doc, key+"="+value) {
			t.Fatalf("docs/go-relay-deploy.md does not mention matching unit directive %s=%s", key, value)
		}
	}
	for _, env := range []string{"GOMEMLIMIT=48MiB", "GOMAXPROCS=1"} {
		if !strings.Contains(doc, env) {
			t.Fatalf("docs/go-relay-deploy.md does not mention unit environment %s", env)
		}
	}

	cfg := parseReleaseConfig(t, filepath.Join(releaseDir, "config", "relay.example.json"))
	requireDocSubstrings(t, "docs/go-relay-deploy.md config consistency", doc, []string{
		cfg.Listen, cfg.Announce, cfg.KeyFile, cfg.ManagementListen,
	})

	mapTemplate := readRepoFile(t, "deploy/go/nginx/cardmind-relay-go-map.conf")
	serverTemplate := readRepoFile(t, "deploy/go/nginx/cardmind-relay-go-server.conf")
	requireDocSubstrings(t, "docs/go-relay-deploy.md nginx consistency", doc, []string{
		"deploy/nginx/cardmind-relay-go-map.conf",
		"deploy/nginx/cardmind-relay-go-server.conf",
		"exact `/`",
		"保留原始 `/`",
		"Upgrade: websocket",
		"Connection: upgrade",
		"location = /session",
		"proxy_pass http://127.0.0.1:9092;",
		"不代理 `/healthz`、`/metrics`",
	})
	if !strings.Contains(mapTemplate, "map $http_upgrade") || !strings.Contains(serverTemplate, "proxy_pass http://127.0.0.1:3341;") {
		t.Fatal("nginx templates no longer match documented behavior")
	}

	for _, rel := range []string{"docs/go-relay.md", "docs/go-relay-probe.md"} {
		text := readRepoFile(t, rel)
		requireDocSubstrings(t, rel, text, []string{
			"docs/go-relay-deploy.md",
			"scripts/package-release.sh",
			"2026-12-18",
			"1a2d7ae",
			"12D3KooW",
			"BXmt9",
			"active",
		})
	}
	readme := readRepoFile(t, "README.md")
	requireDocSubstrings(t, "README.md", readme, []string{
		"scripts/package-release.sh",
		"docs/go-relay-deploy.md",
		"deploy/go/",
		"relay.alexc.cn",
		"2026-12-18",
		"1a2d7ae",
		"12D3KooW",
		"BXmt9",
		"active",
	})
	if string(mustReadFile(t, filepath.Join(releaseDir, "docs", "go-relay.md"))) != readRepoFile(t, "docs/go-relay.md") {
		t.Fatal("packaged docs/go-relay.md differs from repo doc")
	}
	if string(mustReadFile(t, filepath.Join(releaseDir, "docs", "go-relay-probe.md"))) != readRepoFile(t, "docs/go-relay-probe.md") {
		t.Fatal("packaged docs/go-relay-probe.md differs from repo doc")
	}
}
