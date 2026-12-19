#!/bin/sh
# pre-push 门禁自检：可重复跑、退出 0，覆盖验收标准 2–6（并顺带检查 sh -n 与
# 「门禁没有任何日常可用的跳过开关」）。
#
#   sh scripts/pre-push-gate-selftest.sh
#
# 前提：工作区干净；base PATH 上有 go / gofmt / timeout / cargo。
# 如果本机 Go 不在默认 PATH 上，用仅供自检用的前缀把它加进来：
#
#   PRE_PUSH_GATE_SELFTEST_PATH_PREFIX=/path/to/go/bin sh scripts/pre-push-gate-selftest.sh
#
# 自检不跑真实测试：所有「会执行哪些命令」的断言都走门禁的 dry run；
# 真实模式下只跑那些必然在工具链检查阶段就失败的用例（不会执行任何测试命令）。

set -eu

TAG='pre-push-gate-selftest'

ROOT=$(git rev-parse --show-toplevel) || {
  printf '%s: error: 无法定位仓库根。\n' "$TAG" >&2
  exit 1
}
cd "$ROOT"

GATE_SH="$ROOT/scripts/pre-push-gate.sh"
HOOK_SH="$ROOT/scripts/git-hooks/pre-push"
INSTALL_SH="$ROOT/scripts/install-git-hooks.sh"
SELFTEST_SH="$ROOT/scripts/pre-push-gate-selftest.sh"

TMP=$(mktemp -d /tmp/go-pre-push-gate-selftest.XXXXXX)

dirty_backup=''
untracked_file="$ROOT/pre-push-gate-selftest-untracked.tmp"

cleanup() {
  rc=$?
  trap - EXIT HUP INT TERM
  if [ -n "$dirty_backup" ] && [ -f "$dirty_backup" ]; then
    cp "$dirty_backup" "$ROOT/README.md" || true
  fi
  if [ -f "$untracked_file" ]; then
    rm -f "$untracked_file" || true
  fi
  rm -rf "$TMP" || true
  exit "$rc"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

pass_count=0
fail_count=0

ok() {
  pass_count=$((pass_count + 1))
  printf '%s: PASS  %s\n' "$TAG" "$*"
}

bad() {
  fail_count=$((fail_count + 1))
  printf '%s: FAIL  %s\n' "$TAG" "$*" >&2
}

expect_contains() {
  if grep -qF -- "$2" "$1"; then
    ok "$3"
  else
    bad "$3（在 $1 里没找到：$2）"
  fi
}

expect_not_contains() {
  if grep -qF -- "$2" "$1"; then
    bad "$3（在 $1 里意外出现：$2）"
  else
    ok "$3"
  fi
}

expect_line() {
  if grep -qxF -- "$2" "$1"; then
    ok "$3"
  else
    bad "$3（在 $1 里没有整行：$2）"
  fi
}

expect_nonzero() {
  if [ "$1" -ne 0 ]; then
    ok "$2（退出码 $1）"
  else
    bad "$2（期望非 0，实际 0）"
  fi
}

expect_zero() {
  if [ "$1" -eq 0 ]; then
    ok "$2（退出码 0）"
  else
    bad "$2（期望 0，实际 $1）"
  fi
}

# ---------------------------------------------------------------- PATH 工具

base_path=$PATH
if [ -n "${PRE_PUSH_GATE_SELFTEST_PATH_PREFIX:-}" ]; then
  base_path="$PRE_PUSH_GATE_SELFTEST_PATH_PREFIX:$base_path"
fi

tool_path() {
  PATH="$base_path" /bin/sh -c 'command -v "$1" 2>/dev/null' sh "$1" || true
}

tool_dir() {
  _p=$(tool_path "$1")
  if [ -z "$_p" ]; then
    return 1
  fi
  printf '%s' "$(dirname "$_p")"
}

strip_dir() {
  strip_target=$1
  strip_out=''
  strip_saved_ifs=$IFS
  set -f
  IFS=:
  for strip_entry in $base_path; do
    if [ "$strip_entry" = "$strip_target" ]; then
      continue
    fi
    if [ -z "$strip_out" ]; then
      strip_out=$strip_entry
    else
      strip_out="$strip_out:$strip_entry"
    fi
  done
  IFS=$strip_saved_ifs
  set +f
  printf '%s' "$strip_out"
}

# ---------------------------------------------------------------- 门禁调用

gate_rc=0

run_gate() {
  # 用法：run_gate <path> <local_sha> <remote_sha> <files> <dry_run>
  gate_rc=0
  printf 'refs/heads/selftest %s refs/heads/selftest %s\n' "$2" "$3" |
    env PATH="$1" \
      PRE_PUSH_GATE_SELFTEST_FILES="$4" \
      PRE_PUSH_GATE_SELFTEST_DRY_RUN="$5" \
      /bin/sh "$GATE_SH" >"$TMP/gate.out" 2>"$TMP/gate.err" || gate_rc=$?
}

# ---------------------------------------------------------------- 前提检查

printf '%s: 仓库根 %s\n' "$TAG" "$ROOT"
printf '%s: base PATH = %s\n' "$TAG" "$base_path"

if [ -n "$(git status --porcelain)" ]; then
  printf '%s: error: 工作区不干净，自检无法进行（门禁本身要求工作区干净）。\n' "$TAG" >&2
  git status --porcelain >&2
  exit 1
fi

for tool in go gofmt timeout cargo; do
  if [ -z "$(tool_path "$tool")" ]; then
    printf '%s: error: base PATH 上找不到 %s，无法自检。\n' "$TAG" "$tool" >&2
    printf '%s: error: 请把工具所在目录加进 PATH，或设置 PRE_PUSH_GATE_SELFTEST_PATH_PREFIX。\n' "$TAG" >&2
    exit 1
  fi
done

head_sha=$(git rev-parse HEAD)
bogus_sha='1111111111111111111111111111111111111111'

GO_DOCS_FILES='go.mod
go.sum
internal/relay/service.go
README.md
docs/go-relay.md'

RUST_FILES='src/main.rs
tests/e2e.rs
Cargo.toml
Cargo.lock'

no_go_path=$(strip_dir "$(tool_dir go)")
no_cargo_path=$(strip_dir "$(tool_dir cargo)")

# ---------------------------------------------------------------- 验收 9：sh -n

for f in "$GATE_SH" "$HOOK_SH" "$INSTALL_SH" "$SELFTEST_SH"; do
  if /bin/sh -n "$f" 2>"$TMP/shn.err"; then
    ok "sh -n 通过：$f"
  else
    bad "sh -n 失败：$f"
    cat "$TMP/shn.err" >&2
  fi
done

# ---------------------------------------------------------------- 无日常跳过开关

gate_vars=$(grep -o 'PRE_PUSH_GATE_[A-Z0-9_]*' "$GATE_SH" | sort -u || true)
if [ -z "$gate_vars" ]; then
  bad '门禁脚本里没找到任何 PRE_PUSH_GATE_* 环境变量（覆盖入口缺失？）'
else
  leaked=''
  for v in $gate_vars; do
    case "$v" in
      *SELFTEST*) ;;
      *) leaked="$leaked $v" ;;
    esac
  done
  if [ -n "$leaked" ]; then
    bad "门禁读取了非自检专用的环境变量（等于提供了日常跳过开关）：$leaked"
  else
    ok "门禁只读取自检专用环境变量（无日常跳过开关）：$(printf '%s' "$gate_vars" | tr '\n' ' ')"
  fi
fi

# ---------------------------------------------------------------- 验收 2：SHA ≠ HEAD

run_gate "$base_path" "$bogus_sha" "$head_sha" '' 0
expect_nonzero "$gate_rc" '验收2：待推送 SHA 不等于 HEAD → 退出非 0'
expect_contains "$TMP/gate.err" '先检出待推送的那个提交' '验收2：错误信息说明要先检出待推送的那个提交'

# ---------------------------------------------------------------- 验收 3：工作区不干净

: >"$untracked_file"
run_gate "$base_path" "$head_sha" "$head_sha" '' 0
expect_nonzero "$gate_rc" '验收3：存在未跟踪文件 → 退出非 0'
expect_contains "$TMP/gate.err" '工作区不干净' '验收3：错误信息说明工作区不干净'
rm -f "$untracked_file"

dirty_backup="$TMP/README.md.bak"
cp "$ROOT/README.md" "$dirty_backup"
printf '\n<!-- pre-push-gate-selftest 临时改动 -->\n' >>"$ROOT/README.md"
run_gate "$base_path" "$head_sha" "$head_sha" '' 0
expect_nonzero "$gate_rc" '验收3：已跟踪文件有未提交改动 → 退出非 0'
cp "$dirty_backup" "$ROOT/README.md"
dirty_backup=''
if [ -z "$(git status --porcelain)" ]; then
  ok '验收3：自检改动已复原，工作区重新干净'
else
  bad '验收3：自检改动没有复原干净'
  git status --porcelain >&2
fi

# ---------------------------------------------------------------- 验收 4：缺 go

run_gate "$no_go_path" "$head_sha" "$head_sha" "$GO_DOCS_FILES" 0
expect_nonzero "$gate_rc" '验收4：PATH 上没有 go → 退出非 0'
expect_line "$TMP/gate.err" 'pre-push-gate: error: missing-tool: go' '验收4：错误信息点名缺的是 go'
expect_contains "$TMP/gate.err" 'go.dev' '验收4：错误信息给出怎么装 go'
expect_not_contains "$TMP/gate.out" 'cargo test' '验收4：没有降级成只跑 Rust（stdout 无 cargo test）'
expect_not_contains "$TMP/gate.err" 'cargo test' '验收4：没有降级成只跑 Rust（stderr 无 cargo test）'

run_gate "$no_go_path" "$head_sha" "$head_sha" "$RUST_FILES" 0
expect_nonzero "$gate_rc" '验收4：即使待检文件含 Rust，缺 go 仍然失败'
expect_line "$TMP/gate.err" 'pre-push-gate: error: missing-tool: go' '验收4：含 Rust 时也点名缺的是 go（不降级）'

# ---------------------------------------------------------------- 验收 5：只含 Go 与文档

run_gate "$base_path" "$head_sha" "$head_sha" "$GO_DOCS_FILES" 1
expect_zero "$gate_rc" '验收5：dry run 退出 0'
expect_contains "$TMP/gate.out" 'DRY RUN' '验收5：dry run 打印醒目提示'
expect_contains "$TMP/gate.out" 'gofmt -l .' '验收5：计划包含 gofmt -l'
expect_contains "$TMP/gate.out" 'go test -mod=readonly -count=1' '验收5：计划包含 go test -mod=readonly -count=1'
expect_contains "$TMP/gate.out" 'go vet ./...' '验收5：计划包含 go vet ./...'
expect_contains "$TMP/gate.out" 'go mod verify' '验收5：计划包含 go mod verify'
expect_not_contains "$TMP/gate.out" 'cargo test' '验收5：计划不含 cargo test'
expect_not_contains "$TMP/gate.err" 'cargo test' '验收5：stderr 也不含 cargo test'
expect_contains "$TMP/gate.err" 'rust_touched=0' '验收5：Rust 触及判据为未触及'

# ---------------------------------------------------------------- 验收 6：含 Rust 源码/清单

run_gate "$base_path" "$head_sha" "$head_sha" "$RUST_FILES" 1
expect_zero "$gate_rc" '验收6：dry run 退出 0'
expect_contains "$TMP/gate.out" 'cargo test --locked --all-features' '验收6：计划包含 cargo test --locked --all-features'
expect_contains "$TMP/gate.out" 'go test -mod=readonly -count=1' '验收6：Go 仍然必跑'
expect_contains "$TMP/gate.err" 'rust_touched=1' '验收6：Rust 触及判据为触及'

run_gate "$no_cargo_path" "$head_sha" "$head_sha" "$RUST_FILES" 0
expect_nonzero "$gate_rc" '验收6：触及 Rust 且 PATH 上没有 cargo → 退出非 0'
expect_line "$TMP/gate.err" 'pre-push-gate: error: missing-tool: cargo' '验收6：错误信息点名缺的是 cargo'
expect_contains "$TMP/gate.err" 'rustup' '验收6：错误信息给出怎么装 cargo'

# ---------------------------------------------------------------- 收尾

if [ -n "$(git status --porcelain)" ]; then
  bad '自检结束时工作区不干净'
  git status --porcelain >&2
else
  ok '自检结束时工作区干净（可重复跑）'
fi

printf '%s: 通过 %s 项，失败 %s 项\n' "$TAG" "$pass_count" "$fail_count"

if [ "$fail_count" -ne 0 ]; then
  exit 1
fi
exit 0
