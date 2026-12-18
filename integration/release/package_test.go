package release_test

import (
	"bytes"
	"debug/buildinfo"
	"debug/elf"
	"debug/macho"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var wantReleaseFiles = map[string]os.FileMode{
	"BUILD_INFO":                                 0o600,
	"REVISION":                                   0o600,
	"SHA256SUMS":                                 0o600,
	"bin/linux-amd64/cardmind-relay":             0o700,
	"bin/linux-amd64/relay-probe":                0o700,
	"bin/darwin-arm64/relay-probe":               0o700,
	"config/relay.example.json":                  0o600,
	"deploy/systemd/cardmind-relay-go.service":   0o600,
	"deploy/nginx/cardmind-relay-go-map.conf":    0o600,
	"deploy/nginx/cardmind-relay-go-server.conf": 0o600,
	"docs/go-relay.md":                           0o600,
	"docs/go-relay-probe.md":                     0o600,
	"docs/go-relay-deploy.md":                    0o600,
}

var wantReleaseDirs = map[string]bool{
	".":                true,
	"bin":              true,
	"bin/linux-amd64":  true,
	"bin/darwin-arm64": true,
	"config":           true,
	"deploy":           true,
	"deploy/systemd":   true,
	"deploy/nginx":     true,
	"docs":             true,
}

type releaseConfig struct {
	Listen           string   `json:"listen"`
	Announce         string   `json:"announce"`
	KeyFile          string   `json:"key_file"`
	ManagementListen string   `json:"management_listen"`
	AllowedPeers     []string `json:"allowed_peers"`
}

func parseReleaseConfig(t *testing.T, path string) releaseConfig {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var cfg releaseConfig
	if err := dec.Decode(&cfg); err != nil {
		t.Fatalf("config %s is not strict JSON with expected fields: %v", path, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		t.Fatalf("config %s has trailing data: %v", path, err)
	}
	if len(cfg.Listen) == 0 || len(cfg.Announce) == 0 || len(cfg.KeyFile) == 0 || len(cfg.ManagementListen) == 0 || len(cfg.AllowedPeers) == 0 {
		t.Fatalf("config %s missing required fields: %+v", path, cfg)
	}
	return cfg
}

func assertReleasePermissions(t *testing.T, dir string) map[string]os.FileMode {
	t.Helper()
	files, dirs, err := walkRelease(dir)
	if err != nil {
		t.Fatalf("walk release: %v", err)
	}
	for rel, mode := range dirs {
		if mode != 0o700 {
			t.Fatalf("release directory %s mode = %o, want 0700", rel, mode)
		}
		if !wantReleaseDirs[rel] {
			t.Fatalf("unexpected directory in release: %s", rel)
		}
	}
	for rel := range wantReleaseDirs {
		if _, ok := dirs[rel]; !ok {
			t.Fatalf("release directory missing: %s", rel)
		}
	}
	for rel, mode := range files {
		want, ok := wantReleaseFiles[rel]
		if !ok {
			t.Fatalf("unexpected file in release: %s", rel)
		}
		if mode != want {
			t.Fatalf("release file %s mode = %o, want %o", rel, mode, want)
		}
	}
	for rel := range wantReleaseFiles {
		if _, ok := files[rel]; !ok {
			t.Fatalf("required release file missing: %s", rel)
		}
	}
	return files
}

func assertReleaseConfig(t *testing.T, dir, domain string) {
	t.Helper()
	cfg := parseReleaseConfig(t, filepath.Join(dir, "config", "relay.example.json"))
	if cfg.Listen != "/ip4/127.0.0.1/tcp/3341/ws" {
		t.Fatalf("listen = %q", cfg.Listen)
	}
	wantAnnounce := "/dns/" + domain + "/tcp/443/tls/ws"
	if cfg.Announce != wantAnnounce {
		t.Fatalf("announce = %q, want %q", cfg.Announce, wantAnnounce)
	}
	if strings.Contains(cfg.Announce, "REPLACE_WITH") {
		t.Fatalf("announce still contains template placeholder: %q", cfg.Announce)
	}
	if cfg.KeyFile != "/var/lib/cardmind-relay-go/identity.key" {
		t.Fatalf("key_file = %q", cfg.KeyFile)
	}
	if cfg.ManagementListen != "127.0.0.1:9092" {
		t.Fatalf("management_listen = %q", cfg.ManagementListen)
	}
	if len(cfg.AllowedPeers) != 1 {
		t.Fatalf("allowed_peers = %v, want one explicit invalid placeholder", cfg.AllowedPeers)
	}
	placeholder := cfg.AllowedPeers[0]
	if !strings.HasPrefix(placeholder, "REPLACE_WITH_") || !strings.Contains(placeholder, "_") {
		t.Fatalf("allowed_peers placeholder is not explicit: %q", placeholder)
	}
}

func assertBuildRevisionAndInfo(t *testing.T, dir, head, domain string) {
	t.Helper()
	revData, err := os.ReadFile(filepath.Join(dir, "REVISION"))
	if err != nil {
		t.Fatalf("read REVISION: %v", err)
	}
	rev := strings.TrimSpace(string(revData))
	if rev != head {
		t.Fatalf("REVISION = %q, want HEAD %q", rev, head)
	}
	if len(strings.Split(strings.TrimRight(string(revData), "\n"), "\n")) != 1 {
		t.Fatalf("REVISION must be one line, got %q", revData)
	}
	infoData, err := os.ReadFile(filepath.Join(dir, "BUILD_INFO"))
	if err != nil {
		t.Fatalf("read BUILD_INFO: %v", err)
	}
	info := string(infoData)
	required := []string{
		"commit=" + head,
		"module_verify=ok",
		"-mod=readonly",
		"-trimpath",
		"CGO_ENABLED=0",
		"linux/amd64",
		"darwin/arm64",
		"announce_domain=" + domain,
		"go_version=go version ",
		"go_mod_sha256=",
		"go_sum_sha256=",
	}
	for _, want := range required {
		if !strings.Contains(info, want) {
			t.Fatalf("BUILD_INFO missing %q:\n%s", want, info)
		}
	}
	modHash, err := sha256FileHex(filepath.Join(repoRoot(t), "go.mod"))
	if err != nil {
		t.Fatalf("hash go.mod: %v", err)
	}
	sumHash, err := sha256FileHex(filepath.Join(repoRoot(t), "go.sum"))
	if err != nil {
		t.Fatalf("hash go.sum: %v", err)
	}
	if !strings.Contains(info, "go_mod_sha256="+modHash+"\n") {
		t.Fatalf("BUILD_INFO go_mod_sha256 does not match current go.mod")
	}
	if !strings.Contains(info, "go_sum_sha256="+sumHash+"\n") {
		t.Fatalf("BUILD_INFO go_sum_sha256 does not match current go.sum")
	}
}

func assertNoModFileChanges(t *testing.T) {
	t.Helper()
	res := runCmd(t, repoRoot(t), testEnv(), cmdTimeout, "git", "status", "--porcelain", "--", "go.mod", "go.sum")
	if res.code != 0 {
		t.Fatalf("git status go.mod/go.sum exit %d: %s", res.code, res.stderr)
	}
	if strings.TrimSpace(res.stdout) != "" {
		t.Fatalf("release script modified module lock files: %q", res.stdout)
	}
}

func checkELFBinary(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if info.Size() < 1<<20 {
		t.Fatalf("%s is suspiciously small: %d bytes", path, info.Size())
	}
	f, err := elf.Open(path)
	if err != nil {
		t.Fatalf("%s is not ELF: %v", path, err)
	}
	defer f.Close()
	if f.Class != elf.ELFCLASS64 {
		t.Fatalf("%s ELF class = %v, want ELFCLASS64", path, f.Class)
	}
	if f.Machine != elf.EM_X86_64 {
		t.Fatalf("%s ELF machine = %v, want EM_X86_64", path, f.Machine)
	}
	if f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN {
		t.Fatalf("%s ELF type = %v, want executable", path, f.Type)
	}
	for _, prog := range f.Progs {
		if prog.Type == elf.PT_INTERP {
			t.Fatalf("%s has PT_INTERP, want static CGO_ENABLED=0 binary", path)
		}
	}
}

func checkMachOBinary(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if info.Size() < 1<<20 {
		t.Fatalf("%s is suspiciously small: %d bytes", path, info.Size())
	}
	f, err := macho.Open(path)
	if err != nil {
		t.Fatalf("%s is not Mach-O: %v", path, err)
	}
	defer f.Close()
	if f.Magic != macho.Magic64 {
		t.Fatalf("%s Mach-O magic = %#x, want 64-bit", path, f.Magic)
	}
	if f.Cpu != macho.CpuArm64 {
		t.Fatalf("%s Mach-O CPU = %v, want arm64", path, f.Cpu)
	}
	if f.Type != macho.TypeExec {
		t.Fatalf("%s Mach-O type = %v, want executable", path, f.Type)
	}
}

func checkBinaryBuildInfo(t *testing.T, path, wantOS, wantArch, head string) {
	t.Helper()
	bi, err := buildinfo.ReadFile(path)
	if err != nil {
		t.Fatalf("read buildinfo %s: %v", path, err)
	}
	if !strings.Contains(bi.Path, "github.com/alexcdever/cardmind-relay") {
		t.Fatalf("%s buildinfo path = %q, want cardmind-relay module", path, bi.Path)
	}
	settings := map[string]string{}
	for _, s := range bi.Settings {
		settings[s.Key] = s.Value
	}
	if got := settings["GOOS"]; got != wantOS {
		t.Fatalf("%s GOOS = %q, want %q", path, got, wantOS)
	}
	if got := settings["GOARCH"]; got != wantArch {
		t.Fatalf("%s GOARCH = %q, want %q", path, got, wantArch)
	}
	if got := settings["CGO_ENABLED"]; got != "0" {
		t.Fatalf("%s CGO_ENABLED = %q, want 0", path, got)
	}
	if got := settings["-trimpath"]; got != "true" {
		t.Fatalf("%s -trimpath setting = %q, want true", path, got)
	}
	if got := settings["-mod"]; got != "" && got != "readonly" {
		t.Fatalf("%s -mod setting = %q", path, got)
	}
	if got := settings["vcs.revision"]; got != head {
		t.Fatalf("%s vcs.revision = %q, want HEAD %q", path, got, head)
	}
}

var domainishPattern = regexp.MustCompile(`(?i)[a-z0-9][a-z0-9.-]*\.(?:com|net|org|io|dev|co|app|cloud|xyz|cn)\b`)

func assertCleanReleaseContent(t *testing.T, dir string) {
	t.Helper()
	files, _, err := walkRelease(dir)
	if err != nil {
		t.Fatalf("walk release: %v", err)
	}
	root := repoRoot(t)
	home, _ := os.UserHomeDir()
	forbiddenAll := []string{"/Users/", "/home/", root}
	if home != "" && home != "/" {
		forbiddenAll = append(forbiddenAll, home)
	}
	keyMarkers := []string{"PRIVATE KEY-----", "BEGIN OPENSSH PRIVATE KEY", "BEGIN RSA PRIVATE KEY", "BEGIN EC PRIVATE KEY"}
	rels := make([]string, 0, len(files))
	for rel := range files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		for _, bad := range forbiddenAll {
			if bytes.Contains(data, []byte(bad)) {
				t.Fatalf("release file %s contains forbidden local path %q", rel, bad)
			}
		}
		if strings.HasPrefix(rel, "bin/") {
			continue
		}
		text := string(data)
		for _, marker := range keyMarkers {
			if strings.Contains(text, marker) {
				t.Fatalf("release file %s contains private key marker %q", rel, marker)
			}
		}
		if strings.Contains(text, "alexc") {
			t.Fatalf("release file %s contains repository owner/local user marker", rel)
		}
		for _, match := range domainishPattern.FindAllString(text, -1) {
			if match != "relay.example.com" {
				t.Fatalf("release file %s contains non-placeholder domain %q", rel, match)
			}
		}
	}
}

func TestPackageReleaseDefaultCreatesVerifiedRelease(t *testing.T) {
	dir, res := sharedReleaseRun(t)
	if !strings.Contains(res.stderr, "package-release:") {
		t.Fatalf("stderr has no progress lines: %q", res.stderr)
	}
	if strings.Contains(res.stdout, "package-release:") {
		t.Fatalf("stdout contains progress text: %q", res.stdout)
	}
	if strings.TrimSpace(res.stdout) != dir {
		t.Fatalf("stdout = %q, want only release path %q", res.stdout, dir)
	}
	if res.duration >= scriptTimeout {
		t.Fatalf("script took too long: %s", res.duration)
	}
	files := assertReleasePermissions(t, dir)
	if _, ok := files["SHA256SUMS"]; !ok {
		t.Fatal("SHA256SUMS missing")
	}
	head := gitHead(t)
	assertReleaseConfig(t, dir, "relay.example.com")
	assertBuildRevisionAndInfo(t, dir, head, "relay.example.com")
	verifySHA256SUMS(t, dir)
	checkELFBinary(t, filepath.Join(dir, "bin", "linux-amd64", "cardmind-relay"))
	checkELFBinary(t, filepath.Join(dir, "bin", "linux-amd64", "relay-probe"))
	checkMachOBinary(t, filepath.Join(dir, "bin", "darwin-arm64", "relay-probe"))
	checkBinaryBuildInfo(t, filepath.Join(dir, "bin", "linux-amd64", "cardmind-relay"), "linux", "amd64", head)
	checkBinaryBuildInfo(t, filepath.Join(dir, "bin", "linux-amd64", "relay-probe"), "linux", "amd64", head)
	checkBinaryBuildInfo(t, filepath.Join(dir, "bin", "darwin-arm64", "relay-probe"), "darwin", "arm64", head)
	assertCleanReleaseContent(t, dir)
	assertNoModFileChanges(t)
}

func TestPackageReleaseDomainValidation(t *testing.T) {
	fakeDir := t.TempDir()
	fakeGo := filepath.Join(fakeDir, "go")
	fakeScript := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$GO_LOG\"\nexit 97\n"
	if err := os.WriteFile(fakeGo, []byte(fakeScript), 0o700); err != nil {
		t.Fatalf("write fake go: %v", err)
	}
	logPath := filepath.Join(fakeDir, "go-called.log")
	fakePath := fakeDir + ":" + os.Getenv("PATH")

	badDomains := []string{
		"",
		"127.0.0.1",
		"8.8.8.8",
		"192.168.1.10",
		"::1",
		"[::1]",
		"127.1",
		"relay.123",
		"123.456",
		"relay.9",
		"relay",
		"relay.localhost",
		"relay.local",
		"relay.test",
		"relay.invalid",
		"relay.arpa",
		"relay.home.arpa",
		"relay.internal",
		"relay.onion",
		"relay.alt",
		"Relay.example.com",
		"relay.EXAMPLE.com",
		"relay.ONION",
		"relay.example.com.",
		".relay.example.com",
		"relay..example.com",
		"-relay.example.com",
		"relay-.example.com",
		"relay_example.com",
		"relay.example.com:443",
		"relay.example.com/path",
		"relay.example.com/../etc",
		"../relay.example.com",
		"relay example.com",
		"relay.example.com\n",
		"relay.example.com;id",
		"relay.example.com&x",
		"relay.example.com|x",
		"relay.example.com$(id)",
		"relay.example.com`id`",
		"--domain",
		"-x",
		"--help",
		strings.Repeat("a", 64) + ".example.com",
		strings.Repeat("a.", 127) + "example.com",
	}
	argCases := [][]string{
		{"--domain"},
		{"--unknown"},
		{"extra"},
		{"--domain", "relay.example.com", "extra"},
		{"--domain=relay.example.com"},
	}

	baseline, err := filepath.Glob("/tmp/cardmind-relay-release.*")
	if err != nil {
		t.Fatalf("glob baseline: %v", err)
	}
	for _, bad := range badDomains {
		_ = os.Remove(logPath)
		res := runPackageScript(t, map[string]string{"PATH": fakePath, "GO_LOG": logPath}, "--domain", bad)
		if res.code == 0 {
			t.Fatalf("invalid domain %q was accepted; stdout=%q stderr=%q", bad, res.stdout, res.stderr)
		}
		if strings.TrimSpace(res.stdout) != "" {
			t.Fatalf("invalid domain %q printed stdout success path: %q", bad, res.stdout)
		}
		if data, err := os.ReadFile(logPath); err == nil && len(bytes.TrimSpace(data)) > 0 {
			t.Fatalf("invalid domain %q invoked go toolchain before validation: %s", bad, data)
		}
	}
	for _, args := range argCases {
		_ = os.Remove(logPath)
		res := runPackageScript(t, map[string]string{"PATH": fakePath, "GO_LOG": logPath}, args...)
		if res.code == 0 {
			t.Fatalf("invalid args %v were accepted; stdout=%q stderr=%q", args, res.stdout, res.stderr)
		}
		if strings.TrimSpace(res.stdout) != "" {
			t.Fatalf("invalid args %v printed stdout success path: %q", args, res.stdout)
		}
		if data, err := os.ReadFile(logPath); err == nil && len(bytes.TrimSpace(data)) > 0 {
			t.Fatalf("invalid args %v invoked go toolchain before validation: %s", args, data)
		}
	}
	after, err := filepath.Glob("/tmp/cardmind-relay-release.*")
	if err != nil {
		t.Fatalf("glob after invalid cases: %v", err)
	}
	if strings.Join(baseline, "\n") != strings.Join(after, "\n") {
		t.Fatalf("invalid invocations left release directories: before=%v after=%v", baseline, after)
	}

	first := sharedRelease(t)
	res := runPackageScript(t, nil, "--domain", "alt.relay.example.com")
	second := parseReleasePath(t, res)
	t.Cleanup(func() { removeTrackedDir(t, second) })
	if second == first {
		t.Fatalf("release directories are not unique: %q", second)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("first release dir disappeared: %v", err)
	}
	assertReleaseConfig(t, first, "relay.example.com")
	verifySHA256SUMS(t, first)
	assertReleasePermissions(t, first)
	assertReleaseConfig(t, second, "alt.relay.example.com")
	head := gitHead(t)
	assertBuildRevisionAndInfo(t, second, head, "alt.relay.example.com")
	verifySHA256SUMS(t, second)
	assertReleasePermissions(t, second)
}

func writeFakeGo(t *testing.T, dir, script string) (string, string) {
	t.Helper()
	fakeBin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBin, 0o700); err != nil {
		t.Fatalf("mkdir fake bin: %v", err)
	}
	fakeGo := filepath.Join(fakeBin, "go")
	if err := os.WriteFile(fakeGo, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake go: %v", err)
	}
	logPath := filepath.Join(dir, "go-called.log")
	env := map[string]string{
		"PATH":   fakeBin + ":" + os.Getenv("PATH"),
		"GO_LOG": logPath,
	}
	return env["PATH"], logPath
}

func TestPackageReleaseFailureCleansPartialDirAndPrintsNoPath(t *testing.T) {
	baseline, err := filepath.Glob("/tmp/cardmind-relay-release.*")
	if err != nil {
		t.Fatalf("glob baseline: %v", err)
	}
	t.Setenv("P04_RELEASE_BASELINE", strings.Join(baseline, "\n"))
	recordNewDirs := func(t *testing.T) {
		t.Helper()
		after, err := filepath.Glob("/tmp/cardmind-relay-release.*")
		if err != nil {
			t.Fatalf("glob after: %v", err)
		}
		old := map[string]bool{}
		for _, p := range baseline {
			old[p] = true
		}
		var created []string
		for _, p := range after {
			if !old[p] {
				created = append(created, p)
				_ = os.RemoveAll(p)
			}
		}
		if len(created) > 0 {
			t.Fatalf("script left release directories after failure: %v", created)
		}
	}

	t.Run("build failure after verify", func(t *testing.T) {
		dir := t.TempDir()
		fakePath, logPath := writeFakeGo(t, dir, `#!/bin/sh
printf '%s\n' "$*" >> "$GO_LOG"
case " $* " in
  *" mod verify "*) echo "all modules verified"; exit 0 ;;
  *" version "*) echo "go version go1.27.5 test/fake"; exit 0 ;;
  *" build "*) echo "forced build failure" >&2; exit 1 ;;
  *) exit 0 ;;
esac
`)
		res := runPackageScript(t, map[string]string{"PATH": fakePath, "GO_LOG": logPath})
		if res.code == 0 {
			t.Fatalf("script succeeded with forced build failure; stdout=%q", res.stdout)
		}
		if strings.TrimSpace(res.stdout) != "" {
			t.Fatalf("failed script printed stdout path: %q", res.stdout)
		}
		if !strings.Contains(res.stderr, "forced build failure") && !strings.Contains(res.stderr, "package-release:") {
			t.Fatalf("failed script stderr lacks diagnostic: %q", res.stderr)
		}
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read fake go log: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		verifyAt, buildAt := -1, -1
		for i, line := range lines {
			if verifyAt < 0 && strings.Contains(line, "mod verify") {
				verifyAt = i
			}
			if buildAt < 0 && strings.HasPrefix(line, "build ") {
				buildAt = i
				if !strings.Contains(line, "-mod=readonly") || !strings.Contains(line, "-trimpath") {
					t.Fatalf("build invocation missing flags: %q", line)
				}
			}
		}
		if verifyAt < 0 {
			t.Fatalf("go mod verify was not called before build: %q", string(data))
		}
		if buildAt < 0 {
			t.Fatalf("go build was not called: %q", string(data))
		}
		if verifyAt > buildAt {
			t.Fatalf("go mod verify must run before build: %q", string(data))
		}
		recordNewDirs(t)
	})

	t.Run("mod verify failure before release dir", func(t *testing.T) {
		dir := t.TempDir()
		fakePath, logPath := writeFakeGo(t, dir, `#!/bin/sh
printf '%s\n' "$*" >> "$GO_LOG"
echo "forced verify failure" >&2
exit 1
`)
		res := runPackageScript(t, map[string]string{"PATH": fakePath, "GO_LOG": logPath})
		if res.code == 0 {
			t.Fatalf("script succeeded with forced verify failure; stdout=%q", res.stdout)
		}
		if strings.TrimSpace(res.stdout) != "" {
			t.Fatalf("failed script printed stdout path: %q", res.stdout)
		}
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read fake go log: %v", err)
		}
		if strings.Contains(string(data), "build ") {
			t.Fatalf("go build ran after mod verify failure: %q", string(data))
		}
		recordNewDirs(t)
	})
}
