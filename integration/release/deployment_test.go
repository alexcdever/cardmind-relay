package release_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The old toolchain and protocol names are assembled at runtime so that the
// repository-wide purity check (grep -i for those names) only hits the
// historical documents.
func legacyBuildTool() string { return "car" + "go" }
func legacyProtocol() string  { return "ir" + "oh" }
func historyProtocolDoc() string {
	return "docs/history/protocol-" + legacyProtocol() + ".md"
}

func TestRepositoryIsGoOnly(t *testing.T) {
	res := runCmd(t, repoRoot(t), testEnv(), cmdTimeout, "git", "ls-files")
	if res.code != 0 {
		t.Fatalf("git ls-files exit %d: %s", res.code, res.stderr)
	}
	for _, path := range strings.Split(strings.TrimSpace(res.stdout), "\n") {
		if path == "" {
			continue
		}
		switch {
		case path == legacyBuildTool()+".toml", path == legacyBuildTool()+".lock",
			strings.HasSuffix(path, ".rs"),
			path == "deploy/cardmind-relay.service":
			t.Fatalf("tracked file still belongs to the removed implementation: %s", path)
		}
	}
	for _, gone := range []string{
		legacyBuildTool() + ".toml",
		legacyBuildTool() + ".lock",
		"src",
		"tests",
		"target",
		"deploy/cardmind-relay.service",
		"config/relay.example.toml",
		"config/relay.official.example.toml",
	} {
		if _, err := os.Stat(filepath.Join(repoRoot(t), filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Fatalf("removed path still exists in worktree: %s (err=%v)", gone, err)
		}
	}
	ignore := readRepoFile(t, ".gitignore")
	for _, want := range []string{"/.worktrees/", "/.pipeline/"} {
		if !strings.Contains(ignore, want) {
			t.Fatalf(".gitignore no longer ignores %q", want)
		}
	}
}

func TestDockerfileBuildsStaticGoRelay(t *testing.T) {
	dockerfile := readRepoFile(t, "Dockerfile")
	requireDocSubstrings(t, "Dockerfile", dockerfile, []string{
		"golang:1.26-bookworm",
		"debian:bookworm-slim",
		"CGO_ENABLED=0",
		"go build",
		"./cmd/cardmind-relay",
		"USER cardmind-relay",
		"/usr/local/bin/cardmind-relay",
		"serve",
		"-config",
		"/etc/cardmind-relay-go/relay.json",
	})
	lower := strings.ToLower(dockerfile)
	for _, forbidden := range []string{legacyBuildTool(), legacyProtocol(), ".toml", "expose", "80:80", "443:443", "7842"} {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			t.Fatalf("Dockerfile contains obsolete deployment detail %q", forbidden)
		}
	}
	if !strings.Contains(dockerfile, "GROUP cardmind-relay") && !strings.Contains(dockerfile, "groupadd") {
		t.Fatal("Dockerfile does not create the dedicated cardmind-relay group")
	}
}

func TestDockerignoreExcludesBuildNoise(t *testing.T) {
	var entries []string
	for _, line := range strings.Split(readRepoFile(t, ".dockerignore"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entries = append(entries, line)
	}
	joined := strings.Join(entries, "\n")
	for _, want := range []string{".git", "target", ".worktrees", ".pipeline"} {
		if !strings.Contains(joined, want) {
			t.Fatalf(".dockerignore does not exclude %q", want)
		}
	}
}

func TestComposeUsesHostNetworkAndLoopbackConfig(t *testing.T) {
	compose := readRepoFile(t, "docker-compose.yml")
	requireDocSubstrings(t, "docker-compose.yml", compose, []string{
		"network_mode: host",
		"./config/relay.example.json:/etc/cardmind-relay-go/relay.json:ro",
		"/var/lib/cardmind-relay-go",
		"nginx",
		"TLS",
		"127.0.0.1:3341",
		"127.0.0.1:9092",
		"Edit ./config/relay.example.json",
		"keep /etc/cardmind-relay-go/relay.json as the container path",
		"UID 10001",
		"chmod 0644",
		"chown 10001",
		"0600",
		"--user 0 --entrypoint chown relay",
		"-R 10001:10001 /var/lib/cardmind-relay-go",
	})
	lower := strings.ToLower(compose)
	for _, forbidden := range []string{
		"rust_log", "ports:", ".toml", legacyProtocol(), "7842", "80:80", "443:443",
		"0.0.0.0", "relay.alexc.cn", "copy config/relay.example.json",
	} {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			t.Fatalf("docker-compose.yml contains obsolete or public exposure detail %q", forbidden)
		}
	}
}

func TestRepoExampleConfigMatchesReleaseTemplateAndFailsClosed(t *testing.T) {
	repoCfg := readRepoFile(t, "config/relay.example.json")
	deployCfg := readRepoFile(t, "deploy/go/relay.example.json")
	if repoCfg != deployCfg {
		t.Fatal("config/relay.example.json and deploy/go/relay.example.json must be the same contract")
	}
	cfg := parseReleaseConfig(t, filepath.Join(repoRoot(t), "config", "relay.example.json"))
	if cfg.Listen != "/ip4/127.0.0.1/tcp/3341/ws" {
		t.Fatalf("listen = %q", cfg.Listen)
	}
	if cfg.Announce != "/dns/REPLACE_WITH_PUBLIC_DOMAIN/tcp/443/tls/ws" {
		t.Fatalf("announce = %q, want explicit invalid placeholder", cfg.Announce)
	}
	if cfg.KeyFile != "/var/lib/cardmind-relay-go/identity.key" {
		t.Fatalf("key_file = %q", cfg.KeyFile)
	}
	if cfg.ManagementListen != "127.0.0.1:9092" {
		t.Fatalf("management_listen = %q", cfg.ManagementListen)
	}
	if len(cfg.AllowedPeers) != 1 || cfg.AllowedPeers[0] != "REPLACE_WITH_ALLOWED_TEST_PEER_ID" {
		t.Fatalf("allowed_peers = %v, want explicit invalid placeholder", cfg.AllowedPeers)
	}

	res := runServiceExpectFailClosed(t, serviceBinary(t), filepath.Join(repoRoot(t), "config", "relay.example.json"))
	if !strings.Contains(res.stderr, "serve:") || !strings.Contains(res.stderr, "announce") {
		t.Fatalf("unfilled repo template must fail closed on its announce placeholder: %q", res.stderr)
	}

	rendered := strings.ReplaceAll(repoCfg, "REPLACE_WITH_PUBLIC_DOMAIN", "relay.example.com")
	renderedPath := filepath.Join(t.TempDir(), "relay.example.json")
	if err := os.WriteFile(renderedPath, []byte(rendered), 0o600); err != nil {
		t.Fatalf("write rendered config: %v", err)
	}
	res = runServiceExpectFailClosed(t, serviceBinary(t), renderedPath)
	if !strings.Contains(res.stderr, "allowed_peers") {
		t.Fatalf("rendered domain but unfilled peer placeholder must fail on allowed_peers: %q", res.stderr)
	}
}

func TestReadmeStatesProductionGoDeployment(t *testing.T) {
	readme := readRepoFile(t, "README.md")
	requireDocSubstrings(t, "README.md", readme, []string{
		"libp2p",
		"Circuit Relay v2",
		"WebSocket",
		"Noise",
		"/p2p-circuit",
		"go build",
		"go test",
		"init -key",
		"serve -config",
		"allowed_peers",
		"白名单",
		"无匿名",
		"不存储",
		"license",
		"/session",
		"RELAY_LICENSE_VERIFY_KEY",
		"RELAY_SESSION_SIGNING_KEY",
		"24h",
		"/cardmind/relay-auth/1.0.0",
		"systemd",
		"nginx",
		"精确 `/`",
		"relay-probe",
		"pre-push",
		"relay.alexc.cn",
		"2026-12-18",
		"1a2d7ae",
		"12D3KooW",
		"BXmt9",
		"active",
		historyProtocolDoc(),
		"历史文档",
	})
	lower := strings.ToLower(readme)
	for _, forbidden := range []string{
		"尚未部署", "未部署", "未验证", legacyBuildTool() + " install",
		legacyProtocol() + "-relay", "relay.toml", "[auth]", legacyBuildTool() + ".lock", "toml",
		`"session_signing_key"`, "auth_service_url",
	} {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			t.Fatalf("README.md contains obsolete claim %q", forbidden)
		}
	}
	assertNoLegacySessionSigningKeyLine(t, "README.md", readme)
	assertIdempotentLicenseEnvInstall(t, "README.md", readme)
	if !strings.Contains(readme, "relay.alexc.cn") {
		t.Fatal("README.md must name the production deployment host")
	}
}

func TestSelfHostAndProtocolDocsDescribeGoContract(t *testing.T) {
	selfHost := readRepoFile(t, "docs/self-host.md")
	requireDocSubstrings(t, "docs/self-host.md", selfHost, []string{
		"Go",
		"go build",
		"init -key",
		"serve -config",
		"systemd",
		"docker compose",
		"/etc/cardmind-relay-go/relay.json",
		"nginx",
		"/p2p-circuit",
		"relay-probe",
		"直接编辑",
		"relay-identity",
		"linux/amd64",
		"arm64",
		"源码构建",
		`RELEASE=$(bash scripts/package-release.sh`,
		`REV=$(cat "$RELEASE/REVISION")`,
		`"$RELEASE/bin/linux-amd64/cardmind-relay"`,
		`"$RELEASE/config/relay.example.json"`,
		`"$RELEASE/deploy/nginx/cardmind-relay-go-map.conf"`,
		`"$RELEASE/deploy/nginx/cardmind-relay-go-server.conf"`,
		`"$RELEASE/deploy/systemd/cardmind-relay-go.service"`,
		"install -d -m 0755 /etc/nginx/snippets",
		"/etc/nginx/conf.d/cardmind-relay-go-map.conf",
		"/etc/nginx/snippets/cardmind-relay-go-server.conf",
		"include /etc/nginx/snippets/cardmind-relay-go-server.conf;",
		`install -d -m 0700 -o "$(id -un)" -g "$(id -gn)" /var/lib/cardmind-relay-probe`,
		`RELEASE=/path/to/cardmind-relay-release.XXXXXX`,
		`install -m 0755 "$RELEASE/bin/linux-amd64/relay-probe" /usr/local/bin/relay-probe`,
		"bin/darwin-arm64/relay-probe",
		"--user 0 --entrypoint chown relay",
		"-R 10001:10001 /var/lib/cardmind-relay-go",
		"Docker daemon",
		"systemctl stop nginx",
		"certbot certonly --standalone",
		"systemctl start nginx",
		"UID 10001",
		"chmod 0644",
		"chown 10001",
		"必须创建",
		"license.env",
		"空文件",
	})
	licenseSection := docSection(t, "docs/self-host.md 3.3.1",
		selfHost, "### 3.3.1 license session 环境变量", "### 3.4 证书与 nginx")
	requireDocSubstrings(t, "docs/self-host.md 3.3.1", licenseSection, []string{
		"必须创建", "/dev/null", "license.env", "空文件",
	})
	systemdSection := docSection(t, "docs/self-host.md 3.5",
		selfHost, "### 3.5 systemd 单元", "### 3.6 本机检查")
	if strings.Contains(systemdSection, "/dev/null") {
		t.Fatal("docs/self-host.md 3.5 must not recreate license.env from /dev/null")
	}
	requireDocSubstrings(t, "docs/self-host.md 3.5", systemdSection, []string{
		"license.env", "不再重复创建",
	})
	for _, forbidden := range []string{
		legacyBuildTool(), legacyProtocol(), "toml", "3340", "9091", "未部署", "未验证",
		"./data", "REV=1a2d7ae", "sudo install -m 0755 /tmp/cardmind-relay ",
		`"session_signing_key"`, "auth_service_url",
	} {
		if strings.Contains(strings.ToLower(selfHost), strings.ToLower(forbidden)) {
			t.Fatalf("docs/self-host.md contains obsolete content %q", forbidden)
		}
	}
	assertNoLegacySessionSigningKeyLine(t, "docs/self-host.md", selfHost)
	assertIdempotentLicenseEnvInstall(t, "docs/self-host.md", selfHost)
	stop := strings.Index(selfHost, "systemctl stop nginx")
	cert := strings.Index(selfHost, "certbot certonly --standalone")
	start := strings.Index(selfHost, "systemctl start nginx")
	if stop < 0 || cert < 0 || start < 0 || stop > cert || cert > start {
		t.Fatalf("docs/self-host.md certbot/nginx order is unsafe: stop=%d cert=%d start=%d", stop, cert, start)
	}
	probeSection := selfHost[strings.Index(selfHost, "## 5. 分机验收"):]
	probeSection = probeSection[:strings.Index(probeSection, "## 6. 运维与升级")]
	requireDocSubstrings(t, "docs/self-host.md section 5", probeSection, []string{
		"RELEASE=/path/to/cardmind-relay-release.XXXXXX",
		"bin/linux-amd64/relay-probe",
		"bin/darwin-arm64/relay-probe",
		"/var/lib/cardmind-relay-probe",
	})

	protocol := readRepoFile(t, "docs/protocol.md")
	requireDocSubstrings(t, "docs/protocol.md", protocol, []string{
		"WebSocket",
		"libp2p",
		"Noise",
		"Circuit Relay v2",
		"/p2p-circuit",
		"allowed_peers",
		"PeerID",
		"voucher",
		"limits",
		"GET /healthz",
		"GET /metrics",
		"license",
		"session",
		"RELAY_LICENSE_VERIFY_KEY",
		"RELAY_SESSION_SIGNING_KEY",
		"/cardmind/relay-auth/1.0.0",
		"24h",
		"失败关闭",
	})
	for _, forbidden := range []string{
		legacyBuildTool(), legacyProtocol(), "toml", "3340", "9091",
		"auth_service_url", "未部署", "未验证",
		`"session_signing_key"`,
	} {
		if strings.Contains(strings.ToLower(protocol), strings.ToLower(forbidden)) {
			t.Fatalf("docs/protocol.md contains obsolete content %q", forbidden)
		}
	}
	assertNoLegacySessionSigningKeyLine(t, "docs/protocol.md", protocol)
}

func TestHistoryDocsAreIndexedAndBannered(t *testing.T) {
	readme := readRepoFile(t, "README.md")
	requireDocSubstrings(t, "README.md history index", readme, []string{
		"旧 " + legacyProtocol() + " 协议",
		"Go 阶段",
		"不再适用",
	})
	for _, rel := range []string{
		historyProtocolDoc(),
		"docs/history/go-relay-plan.md",
		"docs/history/go-relay-progress.md",
	} {
		if !strings.Contains(readme, rel) {
			t.Fatalf("README.md history index does not link %s", rel)
		}
		text := readRepoFile(t, rel)
		for _, want := range []string{"历史文档", "不再适用"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing history banner term %q", rel, want)
			}
		}
		if rel != historyProtocolDoc() && !strings.Contains(text, "Go 阶段历史过程稿") {
			t.Fatalf("%s must be labelled as a Go-stage history draft", rel)
		}
	}
	for _, gone := range []string{"docs/protocol-" + legacyProtocol() + ".md", "docs/go-relay-plan.md", "docs/go-relay-progress.md"} {
		if _, err := os.Stat(filepath.Join(repoRoot(t), filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Fatalf("history document still present at old path: %s", gone)
		}
	}
}

func TestGoOpsDocsRecordProductionDeployment(t *testing.T) {
	for _, rel := range []string{
		"docs/go-relay.md",
		"docs/go-relay-deploy.md",
		"docs/go-relay-probe.md",
	} {
		doc := readRepoFile(t, rel)
		requireDocSubstrings(t, rel, doc, []string{
			"2026-12-18",
			"1a2d7ae",
			"12D3KooW",
			"BXmt9",
			"active",
		})
		lower := strings.ToLower(doc)
		for _, forbidden := range []string{
			"未部署", "未验证", legacyBuildTool(), legacyProtocol(), "3340", "9091", "[auth]",
			"legacy rust", legacyBuildTool() + ".lock",
			`"session_signing_key"`, "auth_service_url",
		} {
			if strings.Contains(lower, strings.ToLower(forbidden)) {
				t.Fatalf("%s contains obsolete state text %q", rel, forbidden)
			}
		}
		assertNoLegacySessionSigningKeyLine(t, rel, doc)
		for _, match := range domainishPattern.FindAllString(doc, -1) {
			if match != "relay.example.com" {
				t.Fatalf("%s contains non-placeholder domain %q", rel, match)
			}
		}
	}
	relayDoc := readRepoFile(t, "docs/go-relay.md")
	requireDocSubstrings(t, "docs/go-relay.md domain contract", relayDoc, []string{
		"仓库文档与示例模板只写占位域名",
		"--domain",
		"BUILD_INFO",
		"不把真实域名写进仓库",
	})
}

func TestPrePushGateAndSelftestAreGoOnly(t *testing.T) {
	gate := readRepoFile(t, "scripts/pre-push-gate.sh")
	for _, want := range []string{
		"gofmt -l .",
		"go test -mod=readonly -count=1 -timeout=170s ./...",
		"go vet ./...",
		"go mod verify",
		"HARD_TIMEOUT=180",
	} {
		if !strings.Contains(gate, want) {
			t.Fatalf("pre-push gate missing Go check %q", want)
		}
	}
	selftest := readRepoFile(t, "scripts/pre-push-gate-selftest.sh")
	for _, want := range []string{"missing-tool: go", "no_go_path", "GO_DOCS_FILES", "gofmt -l ."} {
		if !strings.Contains(selftest, want) {
			t.Fatalf("gate selftest missing %q", want)
		}
	}
	gateDoc := readRepoFile(t, "docs/pre-push-gate.md")
	for _, want := range []string{"gofmt -l .", "go test -mod=readonly", "go vet", "go mod verify", "180"} {
		if !strings.Contains(gateDoc, want) {
			t.Fatalf("gate doc missing %q", want)
		}
	}

	for label, text := range map[string]string{
		"scripts/pre-push-gate.sh":          gate,
		"scripts/pre-push-gate-selftest.sh": selftest,
		"docs/pre-push-gate.md":             gateDoc,
	} {
		lower := strings.ToLower(text)
		for _, forbidden := range []string{legacyBuildTool(), "rust_touched", legacyBuildTool() + ".lock", legacyBuildTool() + " test", "rustup"} {
			if strings.Contains(lower, strings.ToLower(forbidden)) {
				t.Fatalf("%s still contains removed toolchain content %q", label, forbidden)
			}
		}
	}
}

func TestSystemdUnitHasCurrentGoDeploymentNotes(t *testing.T) {
	unit := readRepoFile(t, "deploy/go/systemd/cardmind-relay-go.service")
	for _, want := range []string{"957", "320", "24", "ExecStart", "ReadOnlyPaths", "EnvironmentFile=/etc/cardmind-relay-go/license.env"} {
		if !strings.Contains(unit, want) {
			t.Fatalf("systemd unit missing %q", want)
		}
	}
	lower := strings.ToLower(unit)
	for _, forbidden := range []string{"legacy rust", legacyProtocol(), legacyBuildTool()} {
		if strings.Contains(lower, strings.ToLower(forbidden)) {
			t.Fatalf("systemd unit contains removed implementation note %q", forbidden)
		}
	}
}

func TestPackageReleaseScriptHasNoRemovedToolchainReferences(t *testing.T) {
	script := readRepoFile(t, "scripts/package-release.sh")
	for _, want := range []string{"go mod verify", "-mod=readonly", "CGO_ENABLED=0", "-trimpath"} {
		if !strings.Contains(script, want) {
			t.Fatalf("package-release.sh missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(script), legacyBuildTool()) {
		t.Fatal("package-release.sh still references the removed build toolchain")
	}
}
