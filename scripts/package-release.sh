#!/usr/bin/env bash
# Build a restricted offline release package for the Go relay and probe.
# Usage: bash scripts/package-release.sh [--domain <fqdn>]
# Only the release directory path is written to stdout on success.

set -euo pipefail
umask 077

DEFAULT_DOMAIN="relay.example.com"
DOMAIN="$DEFAULT_DOMAIN"
RELEASE_ROOT=""
PACKAGE_OK=0

log() {
  printf 'package-release: %s\n' "$*" >&2
}

die() {
  printf 'package-release: error: %s\n' "$*" >&2
  exit 1
}

cleanup() {
  local rc=$?
  trap - EXIT HUP INT TERM
  if [ "$PACKAGE_OK" -ne 1 ] && [ -n "$RELEASE_ROOT" ] && [ -d "$RELEASE_ROOT" ]; then
    case "$RELEASE_ROOT" in
      /tmp/cardmind-relay-release.*) rm -rf -- "$RELEASE_ROOT" || true ;;
    esac
  fi
  exit "$rc"
}

trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

sha256_file() {
  if command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  elif command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    die "no SHA-256 tool found (need shasum or sha256sum)"
  fi
}

domain_is_valid() {
  local d=$1
  local label tld labels_len
  local labels=()

  [ -n "$d" ] || return 1
  [ "${#d}" -le 253 ] || return 1
  case "$d" in
    -* | *[!a-z0-9.-]* | .* | *. | *..*) return 1 ;;
  esac

  local IFS='.'
  read -r -a labels <<< "$d"
  labels_len="${#labels[@]}"
  [ "$labels_len" -ge 2 ] || return 1

  for label in "${labels[@]}"; do
    [ -n "$label" ] || return 1
    [ "${#label}" -le 63 ] || return 1
    case "$label" in
      -* | *- | *[!a-z0-9-]*) return 1 ;;
    esac
  done

  tld="${labels[$((labels_len - 1))]}"
  case "$tld" in
    *[!0-9]*) : ;;
    *) return 1 ;;
  esac
  case "$tld" in
    localhost | local | test | invalid | arpa | internal | onion | alt) return 1 ;;
  esac
  return 0
}

while [ "$#" -gt 0 ]; do
  case "$1" in
    --domain)
      [ "$#" -ge 2 ] || die "--domain requires a value"
      DOMAIN="$2"
      shift 2
      ;;
    --domain=*)
      die "use '--domain <fqdn>' with a separate value"
      ;;
    *)
      die "unknown argument"
      ;;
  esac
done

if ! domain_is_valid "$DOMAIN"; then
  die "invalid --domain: must be a lowercase public DNS name"
fi

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)
REPO_ROOT=$(cd "$SCRIPT_DIR/.." && pwd -P)
cd "$REPO_ROOT"

for required in \
  deploy/go/relay.example.json \
  deploy/go/systemd/cardmind-relay-go.service \
  deploy/go/nginx/cardmind-relay-go-map.conf \
  deploy/go/nginx/cardmind-relay-go-server.conf \
  docs/go-relay.md \
  docs/go-relay-probe.md \
  docs/go-relay-deploy.md \
  go.mod \
  go.sum; do
  [ -f "$required" ] || die "missing required repository file: $required"
done

command -v git >/dev/null 2>&1 || die "git toolchain not found"
git rev-parse --is-inside-work-tree >/dev/null 2>&1 || die "not inside a git work tree"
COMMIT=$(git rev-parse --verify "HEAD^{commit}" 2>/dev/null) || die "cannot resolve HEAD commit"
case "$COMMIT" in
  *[!0-9a-f]* | "") die "invalid HEAD commit id" ;;
esac
[ "${#COMMIT}" -eq 40 ] || die "invalid HEAD commit id"

command -v go >/dev/null 2>&1 || die "go toolchain not found"
command -v mktemp >/dev/null 2>&1 || die "mktemp not found"

MOD_SHA_BEFORE=$(sha256_file go.mod)
SUM_SHA_BEFORE=$(sha256_file go.sum)

log "verifying Go module checksums"
go mod verify >&2

build_binary() {
  local goos=$1
  local goarch=$2
  local pkg=$3
  local out=$4
  GOOS="$goos" GOARCH="$goarch" CGO_ENABLED=0 go build -mod=readonly -trimpath -o "$out" "$pkg" >&2
}

log "building release binaries"
RELEASE_ROOT=$(mktemp -d /tmp/cardmind-relay-release.XXXXXX)
chmod 0700 "$RELEASE_ROOT"
mkdir -p \
  "$RELEASE_ROOT/bin/linux-amd64" \
  "$RELEASE_ROOT/bin/darwin-arm64" \
  "$RELEASE_ROOT/config" \
  "$RELEASE_ROOT/deploy/systemd" \
  "$RELEASE_ROOT/deploy/nginx" \
  "$RELEASE_ROOT/docs"

build_binary linux amd64 ./cmd/cardmind-relay "$RELEASE_ROOT/bin/linux-amd64/cardmind-relay"
build_binary linux amd64 ./cmd/relay-probe "$RELEASE_ROOT/bin/linux-amd64/relay-probe"
build_binary darwin arm64 ./cmd/relay-probe "$RELEASE_ROOT/bin/darwin-arm64/relay-probe"

MOD_SHA_AFTER=$(sha256_file go.mod)
SUM_SHA_AFTER=$(sha256_file go.sum)
[ "$MOD_SHA_BEFORE" = "$MOD_SHA_AFTER" ] || die "go.mod changed during build"
[ "$SUM_SHA_BEFORE" = "$SUM_SHA_AFTER" ] || die "go.sum changed during build"

GO_VERSION_LINE=$(go version)
BUILD_TIME=$(date -u +%Y-%m-%dT%H:%M:%SZ)

log "assembling selected release files"
sed "s|REPLACE_WITH_PUBLIC_DOMAIN|${DOMAIN}|g" deploy/go/relay.example.json > "$RELEASE_ROOT/config/relay.example.json"
if grep -q 'REPLACE_WITH_PUBLIC_DOMAIN' "$RELEASE_ROOT/config/relay.example.json"; then
  die "config template domain placeholder was not rendered"
fi
if ! grep -Fq "\"/dns/${DOMAIN}/tcp/443/tls/ws\"" "$RELEASE_ROOT/config/relay.example.json"; then
  die "rendered announce address is missing"
fi

cp deploy/go/systemd/cardmind-relay-go.service "$RELEASE_ROOT/deploy/systemd/cardmind-relay-go.service"
cp deploy/go/nginx/cardmind-relay-go-map.conf "$RELEASE_ROOT/deploy/nginx/cardmind-relay-go-map.conf"
cp deploy/go/nginx/cardmind-relay-go-server.conf "$RELEASE_ROOT/deploy/nginx/cardmind-relay-go-server.conf"
cp docs/go-relay.md "$RELEASE_ROOT/docs/go-relay.md"
cp docs/go-relay-probe.md "$RELEASE_ROOT/docs/go-relay-probe.md"
cp docs/go-relay-deploy.md "$RELEASE_ROOT/docs/go-relay-deploy.md"

printf '%s\n' "$COMMIT" > "$RELEASE_ROOT/REVISION"
cat > "$RELEASE_ROOT/BUILD_INFO" <<EOF
commit=$COMMIT
built_at_utc=$BUILD_TIME
go_version=$GO_VERSION_LINE
module_verify=ok
build_flags=-mod=readonly -trimpath CGO_ENABLED=0
targets=linux/amd64:cardmind-relay,linux/amd64:relay-probe,darwin/arm64:relay-probe
announce_domain=$DOMAIN
go_mod_sha256=$MOD_SHA_AFTER
go_sum_sha256=$SUM_SHA_AFTER
EOF

payload=(
  "BUILD_INFO"
  "REVISION"
  "bin/darwin-arm64/relay-probe"
  "bin/linux-amd64/cardmind-relay"
  "bin/linux-amd64/relay-probe"
  "config/relay.example.json"
  "deploy/nginx/cardmind-relay-go-map.conf"
  "deploy/nginx/cardmind-relay-go-server.conf"
  "deploy/systemd/cardmind-relay-go.service"
  "docs/go-relay-deploy.md"
  "docs/go-relay-probe.md"
  "docs/go-relay.md"
)

: > "$RELEASE_ROOT/SHA256SUMS"
for rel in "${payload[@]}"; do
  [ -f "$RELEASE_ROOT/$rel" ] || die "missing release payload: $rel"
  hash=$(sha256_file "$RELEASE_ROOT/$rel")
  [ "${#hash}" -eq 64 ] || die "unexpected sha256 value for $rel"
  printf '%s  %s\n' "$hash" "$rel" >> "$RELEASE_ROOT/SHA256SUMS"
done

while IFS= read -r line; do
  hash=${line%%  *}
  rel=${line#*  }
  actual=$(sha256_file "$RELEASE_ROOT/$rel")
  [ "$hash" = "$actual" ] || die "SHA256SUMS self-check failed for $rel"
done < "$RELEASE_ROOT/SHA256SUMS"

chmod 0700 \
  "$RELEASE_ROOT" \
  "$RELEASE_ROOT/bin" \
  "$RELEASE_ROOT/bin/linux-amd64" \
  "$RELEASE_ROOT/bin/darwin-arm64" \
  "$RELEASE_ROOT/config" \
  "$RELEASE_ROOT/deploy" \
  "$RELEASE_ROOT/deploy/systemd" \
  "$RELEASE_ROOT/deploy/nginx" \
  "$RELEASE_ROOT/docs"
chmod 0600 \
  "$RELEASE_ROOT/BUILD_INFO" \
  "$RELEASE_ROOT/REVISION" \
  "$RELEASE_ROOT/SHA256SUMS" \
  "$RELEASE_ROOT/config/relay.example.json" \
  "$RELEASE_ROOT/deploy/systemd/cardmind-relay-go.service" \
  "$RELEASE_ROOT/deploy/nginx/cardmind-relay-go-map.conf" \
  "$RELEASE_ROOT/deploy/nginx/cardmind-relay-go-server.conf" \
  "$RELEASE_ROOT/docs/go-relay.md" \
  "$RELEASE_ROOT/docs/go-relay-probe.md" \
  "$RELEASE_ROOT/docs/go-relay-deploy.md"
chmod 0700 \
  "$RELEASE_ROOT/bin/linux-amd64/cardmind-relay" \
  "$RELEASE_ROOT/bin/linux-amd64/relay-probe" \
  "$RELEASE_ROOT/bin/darwin-arm64/relay-probe"

PACKAGE_OK=1
log "release ready"
printf '%s\n' "$RELEASE_ROOT"
