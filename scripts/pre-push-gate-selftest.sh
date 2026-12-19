#!/bin/sh
# pre-push 门禁自检：可重复跑、退出 0，覆盖「拦得住 / 只跑 Go 清单 / 缺 go 必失败」。
#
#   sh scripts/pre-push-gate-selftest.sh
#
# 前提：工作区干净；base PATH 上有 go / gofmt / timeout。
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

for tool in go gofmt timeout; do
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

no_go_path=$(strip_dir "$(tool_dir go)")

# ---------------------------------------------------------------- sh -n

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

# ---------------------------------------------------------------- SHA ≠ HEAD

run_gate "$base_path" "$bogus_sha" "$head_sha" '' 0
expect_nonzero "$gate_rc" '待推送 SHA 不等于 HEAD → 退出非 0'
expect_contains "$TMP/gate.err" '先检出待推送的那个提交' '错误信息说明要先检出待推送的那个提交'

# ---------------------------------------------------------------- 工作区不干净

: >"$untracked_file"
run_gate "$base_path" "$head_sha" "$head_sha" '' 0
expect_nonzero "$gate_rc" '存在未跟踪文件 → 退出非 0'
expect_contains "$TMP/gate.err" '工作区不干净' '错误信息说明工作区不干净'
rm -f "$untracked_file"

dirty_backup="$TMP/README.md.bak"
cp "$ROOT/README.md" "$dirty_backup"
printf '\n<!-- pre-push-gate-selftest 临时改动 -->\n' >>"$ROOT/README.md"
run_gate "$base_path" "$head_sha" "$head_sha" '' 0
expect_nonzero "$gate_rc" '已跟踪文件有未提交改动 → 退出非 0'
cp "$dirty_backup" "$ROOT/README.md"
dirty_backup=''
if [ -z "$(git status --porcelain)" ]; then
  ok '自检改动已复原，工作区重新干净'
else
  bad '自检改动没有复原干净'
  git status --porcelain >&2
fi

# ---------------------------------------------------------------- 缺 go

run_gate "$no_go_path" "$head_sha" "$head_sha" "$GO_DOCS_FILES" 0
expect_nonzero "$gate_rc" 'PATH 上没有 go → 退出非 0'
expect_line "$TMP/gate.err" 'pre-push-gate: error: missing-tool: go' '错误信息点名缺的是 go'
expect_contains "$TMP/gate.err" 'go.dev' '错误信息给出怎么装 go'
expect_not_contains "$TMP/gate.out" 'would run' '缺工具时没有降级成打印或执行其他检查'

# ---------------------------------------------------------------- 只跑 Go 清单

run_gate "$base_path" "$head_sha" "$head_sha" "$GO_DOCS_FILES" 1
expect_zero "$gate_rc" 'dry run 退出 0'
expect_contains "$TMP/gate.out" 'DRY RUN' 'dry run 打印醒目提示'
expect_contains "$TMP/gate.out" 'gofmt -l .' '计划包含 gofmt -l'
expect_contains "$TMP/gate.out" 'go test -mod=readonly -count=1' '计划包含 go test -mod=readonly -count=1'
expect_contains "$TMP/gate.out" 'go vet ./...' '计划包含 go vet ./...'
expect_contains "$TMP/gate.out" 'go mod verify' '计划包含 go mod verify'
expect_contains "$TMP/gate.out" 'timeout -s KILL 180' '每条命令都有 180 秒硬超时'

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
