#!/bin/sh
# 把被跟踪的 pre-push 薄壳安装到本仓库（所有 worktree 共享）的 hooks 目录。
#
#   sh scripts/install-git-hooks.sh
#
# 安装目标：$(git rev-parse --git-common-dir)/hooks/pre-push，并 chmod +x。
# 不使用 core.hooksPath：相对路径在子目录下 push 会解析错。
#
# 行为：
#   - 目标已存在且内容与 scripts/git-hooks/pre-push 完全一致 → 只报告，无改动（可重复跑）。
#   - 目标已存在且内容不同 → 先备份成 pre-push.backup-<时间戳>，再覆盖。
#   - scripts/pre-push-gate.sh 不存在 → 明确失败（避免装上一个必然报错的钩子）。

set -eu

TAG='install-git-hooks'

log() { printf '%s: %s\n' "$TAG" "$*" >&2; }
err() { printf '%s: error: %s\n' "$TAG" "$*" >&2; }

root=$(git rev-parse --show-toplevel) || {
  err '无法定位仓库根（git rev-parse --show-toplevel 失败）。'
  exit 1
}

src="$root/scripts/git-hooks/pre-push"
gate="$root/scripts/pre-push-gate.sh"

if [ ! -f "$src" ]; then
  err "找不到被跟踪的薄壳：$src"
  exit 1
fi

if [ ! -f "$gate" ]; then
  err "找不到门禁脚本：$gate"
  err '请先切到包含 scripts/pre-push-gate.sh 的分支（例如合并本分支后）再安装。'
  exit 1
fi

common_dir=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null) || common_dir=''
if [ -z "$common_dir" ]; then
  common_dir=$(git rev-parse --git-common-dir) || {
    err '无法定位 git common dir。'
    exit 1
  }
  case "$common_dir" in
    /*) ;;
    *) common_dir="$(pwd)/$common_dir" ;;
  esac
fi

hooks_dir="$common_dir/hooks"
dest="$hooks_dir/pre-push"

mkdir -p "$hooks_dir"

if [ -f "$dest" ] && cmp -s "$src" "$dest"; then
  log "已安装且内容一致，无需改动：$dest"
  exit 0
fi

if [ -f "$dest" ]; then
  backup="$dest.backup-$(date +%Y%m%d%H%M%S)"
  cp "$dest" "$backup"
  log "原有 pre-push 已备份到：$backup"
fi

cp "$src" "$dest"
chmod +x "$dest"

log "已安装：$dest"
log "门禁真源：$gate"
log '验证：git push 时会自动跑；也可手工复现：'
log "  printf 'refs/heads/<branch> <local_sha> refs/heads/<branch> <remote_sha>\\n' | sh $gate"
