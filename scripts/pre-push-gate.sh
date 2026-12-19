#!/bin/sh
# pre-push 全量测试门禁（面向 Go）。
#
# 这是门禁的真源，被 scripts/git-hooks/pre-push 这个被跟踪的薄壳 exec 调用。
# 手工复现（stdin 每行 `<local_ref> <local_sha> <remote_ref> <remote_sha>`）：
#
#   printf 'refs/heads/main <local_sha> refs/heads/main <remote_sha>\n' \
#     | sh scripts/pre-push-gate.sh
#
# 规则：
#   - 只处理 refs/heads/* 的分支推送，待推送 SHA 为全 0（删分支）时跳过。
#   - 待推送 SHA 必须等于当前 HEAD：先检出待推送的那个提交。
#   - 工作区必须干净（git status --porcelain 为空，含未跟踪文件）。
#   - 远端 SHA 为全 0（新分支）时，用空树哈希算 diff。
#   - 待检文件清单为空则跳过，不跑任何测试。
#   - Go 必跑：gofmt -l .、go test -mod=readonly -count=1 -timeout=170s ./...、
#     go vet ./...、go mod verify。
#   - Rust 只在待检文件触及 Rust 源码/清单时才跑 cargo test --locked --all-features。
#   - 工具链缺失一律显式失败并给出安装提示；不静默跳过，不降级成只跑一部分。
#   - 每条命令硬超时 180 秒（timeout -s KILL 180）。
#
# 仅供自检使用的环境变量（日常不要设置，脚本里没有任何跳过真实测试的开关）：
#   PRE_PUSH_GATE_SELFTEST_FILES     用换行分隔的待检文件清单覆盖真实 diff 结果
#   PRE_PUSH_GATE_SELFTEST_DRY_RUN   =1 时只打印将要执行的命令，不执行（会打印醒目提示）；
#                                    0 或未设置 = 关闭，走真实门禁

set -eu

GATE='pre-push-gate'
ZERO_SHA='0000000000000000000000000000000000000000'
HARD_TIMEOUT=180

log() { printf '%s: %s\n' "$GATE" "$*" >&2; }
err() { printf '%s: error: %s\n' "$GATE" "$*" >&2; }

# ---------------------------------------------------------------- 开关与覆盖入口

dry_run=0
case "${PRE_PUSH_GATE_SELFTEST_DRY_RUN:-}" in
  '' | 0) dry_run=0 ;;
  1) dry_run=1 ;;
  *)
    err "PRE_PUSH_GATE_SELFTEST_DRY_RUN（仅自检用）只接受 1（打开）或 0/未设置（关闭），收到：${PRE_PUSH_GATE_SELFTEST_DRY_RUN}"
    exit 1
    ;;
esac

files_override=${PRE_PUSH_GATE_SELFTEST_FILES:-}

if [ "$dry_run" -eq 1 ]; then
  printf '%s: !!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!\n' "$GATE"
  printf '%s: !! DRY RUN（仅自检用）：只打印计划，不执行任何测试命令       !!\n' "$GATE"
  printf '%s: !! 这不是一次真实的门禁放行                                   !!\n' "$GATE"
  printf '%s: !!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!!\n' "$GATE"
fi

# ---------------------------------------------------------------- 仓库根

root=$(git rev-parse --show-toplevel) || {
  err '无法定位仓库根（git rev-parse --show-toplevel 失败），门禁中止。'
  exit 1
}
cd "$root"

# ---------------------------------------------------------------- 工具链检查

missing=0

require_tool() {
  if command -v "$1" >/dev/null 2>&1; then
    return 0
  fi
  err "missing-tool: $1"
  err "  $2"
  missing=1
}

hint_go='缺少 Go 工具链的 go。安装：到 https://go.dev/dl/ 下载安装包，或 brew install go；装好后确认 go version 可用，并把 go 所在目录加进 PATH。'
hint_gofmt='缺少 gofmt（随 Go 工具链一起安装）。安装 Go：https://go.dev/dl/ 或 brew install go；装好后确认 gofmt 在 PATH 上。'
hint_timeout='缺少 GNU coreutils 的 timeout（macOS 的 /bin/sh 没有内建 timeout）。安装：brew install coreutils；装好后确认 timeout -s KILL 180 true 可用。'
hint_cargo='缺少 Rust 工具链的 cargo。安装：https://rustup.rs/ 或 brew install rustup；装好后确认 cargo --version 可用。'

# ---------------------------------------------------------------- 单条命令执行

run() {
  if [ "$dry_run" -eq 1 ]; then
    printf '%s: would run: timeout -s KILL %s %s\n' "$GATE" "$HARD_TIMEOUT" "$*"
    return 0
  fi
  log "run: timeout -s KILL $HARD_TIMEOUT $*"
  rc=0
  timeout -s KILL "$HARD_TIMEOUT" "$@" </dev/null || rc=$?
  if [ "$rc" -ne 0 ]; then
    err "命令失败（退出码 $rc）：timeout -s KILL $HARD_TIMEOUT $*"
    if [ "$rc" -eq 124 ] || [ "$rc" -eq 137 ]; then
      err "退出码 $rc 表示被 timeout 杀掉：这条命令超过了 ${HARD_TIMEOUT} 秒硬超时。"
    fi
    exit 1
  fi
}

# ---------------------------------------------------------------- 主循环

while read -r local_ref local_sha remote_ref remote_sha; do
  case "$remote_ref" in
    refs/heads/*) ;;
    *) continue ;;
  esac
  case "$local_sha" in
    "$ZERO_SHA") continue ;;
  esac

  head_sha=$(git rev-parse HEAD)
  if [ "$head_sha" != "$local_sha" ]; then
    err "待推送的提交 $local_sha 与当前 HEAD $head_sha 不一致：请先检出待推送的那个提交（git checkout $local_sha）再 push。"
    exit 1
  fi

  status=$(git status --porcelain)
  if [ -n "$status" ]; then
    err '工作区不干净（含未跟踪文件），请先提交或清理后再 push：'
    printf '%s\n' "$status" >&2
    exit 1
  fi

  if [ "$remote_sha" = "$ZERO_SHA" ]; then
    remote_sha=$(git hash-object -t tree /dev/null)
  fi

  if [ -n "$files_override" ]; then
    log '警告：PRE_PUSH_GATE_SELFTEST_FILES（仅自检用）生效，待检文件清单被覆盖，真实 diff 不再参与判断。'
    files=$files_override
  else
    files=$(git diff --name-only --no-renames "$remote_sha" "$local_sha")
  fi

  if [ -z "$files" ]; then
    continue
  fi

  # ---- Rust 触及判据（比建议清单更严：任意深度的同名路径 + 任意 .rs 文件）
  rust_touched=0
  set -f
  saved_ifs=$IFS
  IFS='
'
  for f in $files; do
    if [ -z "$f" ]; then
      continue
    fi
    case "$f" in
      src/* | */src/*) rust_touched=1 ;;
      tests/* | */tests/*) rust_touched=1 ;;
      benches/* | */benches/*) rust_touched=1 ;;
      .cargo/* | */.cargo/*) rust_touched=1 ;;
      Cargo.toml | */Cargo.toml) rust_touched=1 ;;
      Cargo.lock | */Cargo.lock) rust_touched=1 ;;
      build.rs | */build.rs) rust_touched=1 ;;
      rust-toolchain | rust-toolchain.* | */rust-toolchain | */rust-toolchain.*) rust_touched=1 ;;
      *.rs) rust_touched=1 ;;
    esac
  done
  IFS=$saved_ifs
  set +f

  # ---- 工具链：Go 必查；Rust 只在触及 Rust 时才查
  missing=0
  require_tool go "$hint_go"
  require_tool gofmt "$hint_gofmt"
  require_tool timeout "$hint_timeout"
  if [ "$rust_touched" -eq 1 ]; then
    require_tool cargo "$hint_cargo"
  fi
  if [ "$missing" -ne 0 ]; then
    err '门禁中止：必需工具缺失。不静默跳过，也不降级成只跑一部分检查。'
    exit 1
  fi

  log "待检文件 $(printf '%s\n' "$files" | wc -l | tr -d ' ') 个；rust_touched=$rust_touched"

  # ---- Go：必跑
  if [ "$dry_run" -eq 1 ]; then
    printf '%s: would run: timeout -s KILL %s gofmt -l .\n' "$GATE" "$HARD_TIMEOUT"
  else
    log "run: timeout -s KILL $HARD_TIMEOUT gofmt -l ."
    fmt_rc=0
    fmt_out=$(timeout -s KILL "$HARD_TIMEOUT" gofmt -l . </dev/null) || fmt_rc=$?
    if [ "$fmt_rc" -ne 0 ]; then
      err "命令失败（退出码 $fmt_rc）：timeout -s KILL $HARD_TIMEOUT gofmt -l ."
      exit 1
    fi
    if [ -n "$fmt_out" ]; then
      err 'gofmt -l 报告以下文件未格式化（请先 gofmt -w）：'
      printf '%s\n' "$fmt_out" >&2
      exit 1
    fi
  fi

  run go test -mod=readonly -count=1 -timeout=170s ./...
  run go vet ./...
  run go mod verify

  # ---- Rust：只在触及 Rust 源码/清单时才跑
  if [ "$rust_touched" -eq 1 ]; then
    run cargo test --locked --all-features
  fi
done

if [ "$dry_run" -eq 1 ]; then
  printf '%s: DRY RUN 结束：以上命令一条都没有执行。\n' "$GATE"
else
  log '门禁通过：允许 push。'
fi
