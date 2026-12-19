# pre-push 门禁（面向 Go）

push 之前跑全量测试的门禁。门禁脚本本身被 Git 跟踪，可审阅、可复现。

## 组成

| 文件 | 作用 |
|---|---|
| `scripts/pre-push-gate.sh` | 门禁真源。读 git 喂进来的待推送 ref，决定跑什么、实际执行 |
| `scripts/git-hooks/pre-push` | 被跟踪的薄壳。用 `git rev-parse --show-toplevel` 定位仓库根后 `exec` 到门禁真源 |
| `scripts/install-git-hooks.sh` | 把薄壳装到 `$(git rev-parse --git-common-dir)/hooks/pre-push` 并 `chmod +x` |
| `scripts/pre-push-gate-selftest.sh` | 门禁自检，可重复跑，覆盖「拦得住 / 跑什么 / 缺工具怎么办」 |

不用 `core.hooksPath`：相对路径在子目录下 push 会解析错。薄壳每次都用
`git rev-parse --show-toplevel` 现算仓库根，所以在任何子目录、任何 worktree 里 push 都指向同一份门禁。

## 安装

```bash
sh scripts/install-git-hooks.sh
```

- 目标已存在且内容一致 → 只报告，不改动（可重复跑）。
- 目标已存在且内容不同 → 先备份成 `pre-push.backup-<时间戳>`，再覆盖。
- `scripts/pre-push-gate.sh` 不存在 → 明确失败，不会装上一个必然报错的钩子。

安装目标在 git common dir，所有 worktree 共用一份钩子。

## 门禁做什么

1. 逐行读 stdin 的 `<local_ref> <local_sha> <remote_ref> <remote_sha>`。
2. 只处理 `refs/heads/*` 的分支推送；`local_sha` 为全 0（删分支）时跳过。
3. `local_sha` 必须等于 `git rev-parse HEAD`，否则失败并提示先检出待推送的那个提交。
4. `git status --porcelain` 必须为空（含未跟踪文件），否则失败。
5. `remote_sha` 为全 0（新分支）时换成空树哈希，再
   `git diff --name-only --no-renames <remote_sha> <local_sha>` 取待检文件清单。
6. 清单为空 → 跳过，不跑任何测试。
7. **Go 必跑**（四项，缺一不可）：
   - `gofmt -l .`（输出非空即失败，列出未格式化的文件）
   - `go test -mod=readonly -count=1 -timeout=170s ./...`
   - `go vet ./...`
   - `go mod verify`
8. **Rust 只在本次改动触及 Rust 源码/清单时才跑** `cargo test --locked --all-features`。

每条命令都套 `timeout -s KILL 180`（单条命令硬超时 180 秒）。

### Rust 触及判据

待检文件里出现下列任意一条即视为触及 Rust：

- 路径落在 `src/`、`tests/`、`benches/`、`.cargo/` 下（任意深度，含 `crates/x/src/y.rs`）
- 文件名是 `Cargo.toml`、`Cargo.lock`、`build.rs`、`rust-toolchain`、`rust-toolchain.*`（任意深度）
- 任意 `.rs` 文件

比「只匹配仓库根下的那几个前缀」更严：多跑一次 cargo 是安全的，漏跑不是。

## 工具链缺失

工具链检查在执行任何命令之前做完。缺哪个就点名哪个并给出安装提示，然后退出非 0：
**不静默跳过，也不降级成只跑一部分检查**（例如缺 `go` 时不会退化成「只跑 Rust」）。

- `go` / `gofmt`：https://go.dev/dl/ 或 `brew install go`
- `cargo`：https://rustup.rs/ 或 `brew install rustup`
- `timeout`：GNU coreutils，`brew install coreutils`（macOS 的 `/bin/sh` 没有内建 `timeout`）

`cargo` 只在待检文件触及 Rust 时才要求存在。

## 手工复现一次门禁

```bash
printf 'refs/heads/<branch> <local_sha> refs/heads/<branch> <remote_sha>\n' \
  | sh scripts/pre-push-gate.sh
```

## 自检

```bash
sh scripts/pre-push-gate-selftest.sh
```

- 前提：工作区干净；base PATH 上有 `go`、`gofmt`、`timeout`、`cargo`。
- Go 不在默认 PATH 上时，用仅供自检用的前缀把它加进来：

  ```bash
  PRE_PUSH_GATE_SELFTEST_PATH_PREFIX=/path/to/go/bin sh scripts/pre-push-gate-selftest.sh
  ```

- 自检不跑真实测试：「会执行哪些命令」的断言全部走 dry run；
  真实模式下只跑那些必然在工具链检查阶段就失败的用例。
- 临时改动（未跟踪文件、README 追加一行）会在自检结束时复原，自检可重复跑。

## 仅供自检使用的环境变量

门禁**没有**任何日常可用的「跳过测试」开关。只有两个自检专用入口：

| 变量 | 作用 |
|---|---|
| `PRE_PUSH_GATE_SELFTEST_FILES` | 用换行分隔的待检文件清单覆盖真实 diff 结果（会打印警告） |
| `PRE_PUSH_GATE_SELFTEST_DRY_RUN` | `=1` 时只打印将要执行的命令、不执行；会打印醒目的 DRY RUN 横幅。`0` 或未设置 = 关闭，走真实门禁 |

日常不要设置这两个变量。`git push --no-verify` 仍然能绕过本地钩子，这是 git 的既有行为。

## 已知边界

- 钩子挂在本地 `.git/hooks`，`--no-verify` 可绕过；它是「帮自己别把坏代码推上去」，不是服务端强制门禁。
- 门禁不设置 `GOMODCACHE` / `GOCACHE`，沿用调用者的环境。
- 门禁要求工作区干净，所以未提交的改动不会被门禁覆盖。
