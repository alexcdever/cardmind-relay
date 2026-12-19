# Go 受限中继进度台账（p04）

> **历史文档，仅记录已结束的 Rust/iroh 阶段，不再适用。** 当前 Go 契约见
> [`docs/protocol.md`](../protocol.md)，项目入口见 [`README.md`](../../README.md)。

以下是历史进度原文：

> 状态仅使用「未开始 / 进行中 / 已完成」。`p04-relay`、`p04-probe`、`p04-release` 与 `p04-id` 已完成（`p04-release` 仅本机脚本/模板/文档与本机同源实测，不是实际部署；含探针私钥目录属主命令修正；`p04-id` 仅本机真实 CLI/HTTP 复验与测试补充，生产 journal 只读核对因本机 SSH 不可达未完成，无代码修复、无新 release）。真实 nginx/`nginx -t`、真实 systemd 安装/启动、Linux 二进制运行、真实双异网与生产部署均未开始/未验证；P0-4 外部跨网项仍未开始。

## 部署后身份核验（p04-id）

已完成（仅限本机实测与测试补充；生产 journal 只读核对未完成，真实双异网验收保持阻塞；本轮未修改产品实现、生产配置或部署）。以 `1a2d7ae` 为基线，开始进度提交 `e0bda91`；完成进度由本文件最后的单独提交记录。

- 本机实测（真实编译后的 CLI，临时身份文件与临时配置，同一 Ed25519 密钥）：
  - `init` 输出公开 PeerID；同一密钥两次启动真实 `serve`，两次 `/healthz` 均返回 200、`status` 为 `ok`、`peer_id` 等于 `init` 输出；重启前后 PeerID 一致。
  - 身份文件保持普通文件 0600，重启前后内容未被改写；重复 `init` 不覆盖既有身份文件。
  - 启动与停止日志无 stderr 输出，stdout/stderr 均未泄漏私钥字节、十六进制或 Base64 编码。
  - 以上仅为本机回环事实，不代表真实双异网或生产部署验证。
- 既有重启集成测试（`integration/relay/identity_test.go` 的 `TestIdentityInitAndServiceRestart`）已覆盖真实编译二进制、`init`、密钥 0600/不覆盖、两次真实 `serve` 的 `peer_id=` 一致、SIGTERM 退出码 0 与日志/私钥泄漏检查；本轮补充两次服务的 `/healthz` 真实 HTTP 断言（HTTP 200、`status == "ok"`、`peer_id` 等于 `init` 输出），提交 `3907e46`。临时把期望值改为错误 ID 时断言按预期失败（日志 `/tmp/p04-id-logs/negative-healthz-mismatch.log`），随后已还原，无产品代码改动。
- 生产 journal 只读核对未完成：本机执行 `ssh dogcloud` 返回 `Permission denied (publickey,password)`，`ssh openclaw` 返回 `Host key verification failed`，因此无法取得 dogcloud 首次启动日志或生产 `/healthz` 与 `init` 的对照。无生产日志证据，不生造生产值。
- 需要 OpenClaw 补交的只读事实：dogcloud 首次启动与重启的 journal 日志（仅日志文本，不回传私钥内容）；生产 `init` 输出的公开 PeerID 与两次 `/healthz` 返回的 `status`/`peer_id` 对照；生产身份文件权限与重启前后是否改写的只读核对结果。补齐前生产部署后身份核验保持未验证。
- 结论：本机实测与既有测试均未发现身份缺陷，无代码修复结论，不产生新 release（现有发布与部署产物不变）；不声称真实双异网或生产部署验证通过。真实双异网验收与 P0-4 外部跨网项保持未开始/阻塞。下文三轮记录为交付时的历史状态。

## 1. 三轮状态

| 轮次 | 内容 | 状态 |
|---|---|---|
| p04-relay | 受限 Go 中继服务实现、验收测试、结构判据与文档（含复核三轮：公告保留用途域拒绝与配置错误信息不回显字段名） | 已完成 |
| p04-probe | 分机验收工具与反向代理实测（本机等效；P0-4 外部跨网项仍未开始；含返修轮与返修轮二） | 已完成 |
| p04-release | 打包、部署模板与运维说明 | 已完成 |
| 外部核验 | 真实双异网、公网部署与外部中继实测（外部未部署、未验证） | 未开始 |

## 2. p04-relay 条目与状态

| 条目 | 本轮实现自验/后续核验 | 状态 |
|---|---|---|
| 计划与开始进度文档单独提交、首轮实现自验（criterion 1–7、文档） | 本轮实现自验 | 已完成 |
| 追加轮：方向性转发字节指标（保留合计）与中继端主动外拨 ConnectionGater 门禁（先红后绿、补测与文档） | 本轮实现自验 | 已完成 |
| 复核轮：本地历史顺序重排（第 5 条真实转发红测前移；旧尖端 `ce2059b` 与旧失败证据记录在 executor.md；新树与旧尖端树一致） | 本轮实现自验 | 已完成 |
| 复核轮：公告 DNS 拒绝 IP 字面量、数字末标签/数字主机与简写、尾点、非法/空标签及 `.local` 等特殊域，纯语法不外部解析（真实 serve 入口先红后绿） | 本轮实现自验 | 已完成 |
| 复核轮：反代共享 IP 默认仅 8 预留说明（默认 `max_reservations_per_ip=8`，反代后客户端共享代理 IP 回环，仅 8 个预留；p04-probe/部署须显式评估调高） | 本轮实现自验 | 已完成 |
| 复核轮：结构判据、全量门禁、黑盒自检与完成进度单独提交 | 本轮实现自验 | 已完成 |
| 复核二轮：开始计划/进度单独提交（重开 p04-relay 进行中） | 本轮实现自验 | 已完成 |
| 复核二轮：身份文件种子与公钥一致性、非规范编码校验（真实 CLI 先红后绿；坏身份正常非零退出；重启成功对照） | 本轮实现自验 | 已完成 |
| 复核二轮：管理接口仅 GET，HEAD 及非 GET 返回 405（真实 HTTP 请求先红后绿） | 本轮实现自验 | 已完成 |
| 复核二轮：文档修正、结构判据基线与改后实测、全量门禁与黑盒自检、完成进度单独提交 | 本轮实现自验 | 已完成 |
| 复核三轮：开始计划/进度单独提交（重开 p04-relay 进行中） | 本轮实现自验 | 已完成 |
| 复核三轮：公告拒绝保留用途域（`.onion`/`.alt` 及同类，保留 `.example` 占位，纯语法不外部解析；真实 serve CLI 先红后绿且主动非零非超时） | 本轮实现自验 | 已完成 |
| 复核三轮：配置错误信息不回显未知/重复字段名等用户输入（真实 serve CLI 先红后绿且主动非零非超时） | 本轮实现自验 | 已完成 |
| 复核三轮：文档修正、结构判据基线与改后实测、全量门禁与黑盒自检、完成进度单独提交 | 本轮实现自验 | 已完成 |
| 分机验收工具与反向代理实测 | 后续核验（p04-probe，仅本机等效） | 已完成 |
| 打包、部署模板与说明 | 后续核验（p04-release，仅本机脚本/模板/文档验收） | 已完成 |
| 真实双异网、公网部署与外部中继验证 | 后续核验（外部） | 未开始 |

## 3. 红绿链（重排后的当前分支链）

- 计划/开始进度：`49d0f29`。
- criterion 1：红 `9197ff8` → 绿 `caacdb5` → 重构/补测 `811d390`。
- criterion 2：红 `8c95050` → 绿 `747acea` → 重构/补测 `811d390`。
- criterion 3：红 `901e1e5` → 绿 `47345f6` → 重构 `76d79d9`。
- criterion 4/5 真实红绿重排：
  - criterion 4 红测试 `a88c1a5`；风格修复 `5d6eb46`。
  - criterion 5 真实转发红测 `a430793`（真实双 host 经 serve 预留/转发；因此时上游 HOP 服务未提供，失败于 `protocols not supported: [/libp2p/circuit/relay/0.2.0/hop]`；日志 `rebase2-red-forwarding-c8xkcmc5.log`）。
  - 同一上游 `relay.New` 链路同时转绿第 4、5 项：`e37a2c9`（合并原 `f9546cd` 中继注册/ACL/公告与 `0a8d25c` 活跃指标及关闭生命周期代码；Go 全量通过 `rebase2-green-c4c5-iq3_3gkz.log`）。
  - 文档红绿拆分：红 `d76cc07`（缺 `docs/go-relay.md`，日志 `rebase2-red-docs-e4cptsfk.log`）→ 绿 `f05f323`（`rebase2-green-docs-mtt8yed0.log`）。
- criterion 6：红 `a7b6491`（`TestServiceEnforcesConnectionLimit` 失败）→ 绿 `d4c5e50` → 映射测试 `e61ef10`。
- 旧版标注/外部说明：`7d3e45b`；代理环境隔离：`f1c477c`；首轮完成进度：`4d35943`。
- 追加轮（方向指标与主动外拨门禁）：计划修正 `e628c3f`；重开进度 `47d50d6`；红 `f15caea`（方向指标缺失 + 服务 host 主动外拨未被拒，日志 `followup-red-kc5uv6ez.log`）→ 绿 `5a892e9`（`followup-green-oolhtdyq.log`）→ 补测 `fd4ce4b`；文档 `6d69f9b`；计划完成 `b26f112`；完成进度 `003f74c`。
- 复核轮：计划重开与反代/ DNS 要求 `9b93271`；进度重开 `06c70b9`；DNS 红 `66478f3`（真实 serve 接受 `/dns/127.0.0.1`、`/dns4/127.0.0.1`、`/dns/192.168.1.10`、`/dns/8.8.8.8`、`/dns/127.1`、`relay.123` 等，日志 `dns-red-xuv06478.log`）→ 绿 `78d2512`（`dns-green-x8scklfp.log`）→ 边界补测 `77a6c44`；现状文档 `b967359`；计划完成 `8fe8e51`；完成进度为本文件最后的单独提交。

## 4. 历史重排说明与旧证据

- 重排前本地 `p04-relay` 尖端为 `ce2059b`；原顺序中 `e089b83` 的转发行为测试直接 PASS、仅文档检查失败，按审查要求**不把文档失败算作第 5 项功能红灯**，也未伪造失败。为使第 5 条有真实入口红灯，在本地未共享分支重排提交顺序，原测试与内容全部保留，旧尖端与旧日志记录在 `.pipeline/executor.md`。
- 重排后真实转发红测 `a430793` 的原因是中继 HOP 能力尚未实现（非文档、非指标缺失）；`e37a2c9` 用上游 `relay.New` 同一链路同时转绿第 4、5 项。重放后新链提交 `003f74c` 与原旧尖端 `ce2059b` 树内容完全一致（随后再追加复核轮 DNS/文档提交）。
- 旧提交事实保留记录：原 `f9546cd`→`0a8d25c` 合并进新 `e37a2c9`；原 `e089b83` 拆分为转发红 `a430793` 与文档红 `d76cc07`；原 `989c351`→`f05f323`；其余原提交以等价 diff 重放为新 SHA，旧失败事实与纠正过程如实记录，不删除原测试、不弱化断言。

## 5. 结构判据与全量自检

- 结构工具：crapper `fdd0c01387e4211c74b23c2cdd11c06d90883838`、dryer `ad371d460854b937039410d2c3889a4da94a753a`、mutator `264dc965fa79b60942018143e7e323b517635a69`（`.pipeline/tools/` 并排，`.venv` 实体目录，tree-sitter-language-pack 1.29.0 pin `<2`，解析器缓存按 sha256 校验；不入提交）。
- 结构基线（复核轮 DNS 修改后、补测前）：crapper exit 0；dryer 无重复；config mutator 99.3%（134/136，`isAllDigits` 空串分支未覆盖、`ch > '9'` 边界存活，日志 `review-mut-config-base-1052o_qp.log`）；补测后最终：crapper `--threshold 10 internal cmd` exit 0（`review-final-crap-x4wsvxgo.log`）；dryer `--threshold 0.8 internal cmd` exit 0 无重复（`review-final-dry-4mzccwfu.log`）；mutator 全部 100% 零存活零未覆盖：config 136/136、identity 45/45、metrics 12/12、acl 1/1、tracer 2/2、service 8/8、gater 6/6、directional 5/5、cmd 26/26（manage/resources 0 sites；`review-final-mut-*.log`）。
- 最终全量门禁（`/tmp/p04-lead.oBJofknR/run`，每条 180 秒硬超时）：
  - `go test -mod=readonly -count=1 -timeout=170s ./...` exit 0（`review-go-test-4s79hcsz.log`）
  - `go vet ./...` exit 0（`review-go-vet-9b4vggpf.log`）；`go mod verify` all modules verified（`review-go-verify-nddj9wvv.log`）；`gofmt -l ./cmd ./internal ./integration` 空（`review-gofmt-lgzs8ea5.log`）；`git diff --check 5cdde08..HEAD` 与工作区 `git diff --check` exit 0（`review-diff-check-i2gvyyrh.log`、`review-worktree-diff-check-asdq6isp.log`）
  - `cargo test --locked --all-features` 43 项通过（`review-cargo-test-y2foec_7.log`）；`cargo fmt --check` exit 0（`review-cargo-fmt-ld72ikh5.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings` exit 0（`review-cargo-clippy-6m_ooixk.log`）
- 独立黑盒驱动（`/tmp/p04-relay-blackbox`，含方向指标合计校验）：构建 `review-blackbox-build-nlpwc0fz.log`；`BLACKBOX PASS ALL` exit 0（`review-blackbox-run-y89wvio4.log`）。
- 反代共享 IP 特别说明：默认 `max_reservations_per_ip=8`；反向代理后客户端共享代理 IP（回环），默认仅 8 个预留；计划、现状文档与本进度均明确提示，`p04-probe` 反代实测及后续部署须显式评估/调高该上限。

## 6. 边界与后续核验

- 已验证：本机回环真实独立进程与真实仅 WebSocket、Noise 安全层 host；预留公告/voucher/白名单、受限连接、Noise 加密双向逐字节、分方向转发字节计数与合计一致、数据阶段预留指标不变、无 payload/票据/私钥日志或落盘；超额预留/并发/流量/时长/连接上限有界并恢复；中继 host 主动外拨被 ConnectionGater 拒绝；公告拒绝 IP/数字主机/简写/尾点与保留用途域（含 `.localhost`/`.home.arpa`/`.onion`/`.alt` 等，保留 `.example` 占位）且不做外部解析；配置错误不回显未知/重复字段名或字段值；身份种子/内嵌公钥不一致与非规范编码失败关闭且正常非零退出；管理接口 HEAD 等非 GET 返回 405 且 Allow 仅 GET；旧 Rust 43 项全绿。公告域校验仅为语法/保留域规则，不代表真实 DNS 解析或公网可达。
- 未声称/未覆盖：不抓线字节、不读进程内存、不做内核/磁盘取证；不覆盖真实双异网、公网 DNS/TLS 终止、反向代理实测、长期运行与部署后验证；外部未部署、未验证，留给 p04-probe、p04-release 与外部核验。
- 约束遵守：只动原 scope；未改 CardMind、许可服务、旧 Rust/旧文档内容、主机配置与 reviewer.md；未连接生产或外部测试；未 push；本地历史重排原因、旧尖端与旧证据如实记录于 executor.md。

## 7. 复核二轮（身份完整性与 HEAD 拒绝）

- 状态：已完成。
- 第三轮独审反馈：0600 身份文件仅改种子字节（第 5 字节）后公钥不变仍可启服；管理接口 HEAD 返回 200 与“仅 GET”不符。
- 开始提交（单独）：计划重开 `8cd5694`；进度重开 `5d010e7`。
- 身份修复（验收标准 1）：
  - 红 `c81f294`：真实 CLI 测试 `TestIdentityServeRejectsTamperedKeyAndRestartsWithValidKey` 验证 0600 文件种子第 5 字节翻转、内嵌公钥末字节翻转后 serve 仍持续运行超过 3 秒（超时判拒启失败），日志 `f2-id-red-ypmfy1xm.log`。
  - 绿 `0070717`：解析后重算 Ed25519 规范 protobuf 编码并比对输入，同时由种子重推公钥并与内嵌公钥/私钥尾段核对，不一致或非规范内容拒绝且错误不含密钥；坏身份进程正常非零退出，恢复原身份后连续两次 serve 启动/重启同 PeerID 并 SIGTERM exit 0；日志 `f2-id-green-4mnef9iu.log`、`f2-id-unit-lre2iymc.log`。
  - 重构/补测 `2feae40`：拆分规范编码与公钥一致性校验；`internal/identity` 增加冗余公钥回显（96 字节）与 protobuf 字段重排拒绝用例；日志 `f2-id-refactor-unit-ktanolcw.log`、`f2-id-refactor-int-ypboqv3n.log`。
- 管理接口修复（验收标准 3）：
  - 红 `50c0bbf`：真实 serve HTTP 测试 `TestManagementEndpointsRejectNonGETIncludingHEAD` 在 `HEAD /healthz` 收到 200 而期望 405，日志 `f2-head-red-ubbvwgcq.log`。
  - 绿 `1b476f5`：仅 GET 守卫，HEAD/POST/PUT/DELETE/OPTIONS/PATCH 返回 405 且仅声明 `Allow: GET`，未知路径 404；日志 `f2-head-green-nlgyddze.log`、`f2-head-unit-bfhbmthj.log`。
  - 重构/补测 `c303b98`：化简 GET 守卫并在单元测试参数化覆盖 HEAD 等方法与 Allow 头；日志 `f2-head-refactor-unit-f8mp8loz.log`、`f2-head-refactor-int-cyixkp8_.log`。
- 现状文档：`2d0836c` 更新 `docs/go-relay.md` 身份完整性校验与管理方法策略。
- 结构判据（所有命令经 `/tmp/p04-lead.oBJofknR/run`，180 秒硬超时；工具版本不变）：
  - 命令：`crapper --threshold 9.99 internal cmd`；`dryer --threshold 0.8 internal cmd`；`mutator --no-coverage --mutate-all --max-workers 4 --timeout-factor 2 --test-command "go test -mod=readonly -count=1 -timeout=30s <包>" <实现文件>` 逐文件运行 11 个实现文件。
  - 改前完整基线（4251452/5d010e7）：crapper exit 0，最差 8.2（`f2-base-crap-gim55rjd.log`）；dryer exit 0 无重复（`f2-base-dry-ire0m5yn.log`）；mutator 全 100% 零存活零未覆盖：config 136/136、identity 45/45、metrics 12/12、handler 0、acl 1/1、directional 5/5、gater 6/6、resources 0、service 8/8、tracer 2/2、main 26/26，合计 241/241（`f2-base-mut-*.log`）。
  - 身份最小实现后基线（0070717）：crapper exit 0，最差 9.5（`validateEd25519Material` CC8 71.4%；`f2-idbase-crap-76pf6zco.log`）；dryer exit 0 无重复；mutator identity 53/56、3 存活（`|| -> &&`，`f2-idbase-mut-identity-ckzeai46.log`）。
  - 身份重构后（2feae40）：crapper exit 0 最差 8.2（`f2-idref-crap-4_9bgvlp.log`）；mutator identity 53/53、100%、零存活零未覆盖（`f2-idref-mut-identity-63uji4c1.log`）。
  - 管理最小实现后基线（1b476f5）：crapper/dryer exit 0；mutator handler 1/1、100%（`f2-headbase-crap-21_ebz6_.log`、`f2-headbase-dry-wwa8x6tx.log`、`f2-headbase-mut-handler-n_qjeyl_.log`）。
  - 最终（c303b98）：crapper exit 0 最差 8.2（`f2-final-crap-559y_ejc.log`）；dryer exit 0 无重复（`f2-final-dry-_erwo9ol.log`）；mutator 全部 100% 零存活零未覆盖：config 136/136、identity 53/53、metrics 12/12、handler 1/1、acl 1/1、directional 5/5、gater 6/6、resources 0、service 8/8、tracer 2/2、main 26/26，合计 250/250（`f2-final-mut-*.log`）。
- 全量门禁（`bash /tmp/p04-lead.oBJofknR/full fix4`，每条 180 秒硬超时）：
  - `go test -mod=readonly -count=1 -timeout=170s -v ./...` exit 0，7 包全通过（`fix4-go-ea85wmcg.log`）；`go vet ./...` exit 0（`fix4-vet-p_6n7ik5.log`）；`go mod verify` all modules verified（`fix4-mod-u7y4senf.log`）；`gofmt -l` 空（`fix4-fmt-k8jqu8fv.log`）；`git diff --check` exit 0（`f2-diff-check-ppcjkfn4.log`）。
  - `cargo test --locked --all-features` 43 项通过（30+5+3+5、无跳过；`fix4-rust-0fkehpy_.log`）；`cargo fmt --check` exit 0（`fix4-rustfmt-rpa0b56q.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings` exit 0（`fix4-clippy-iz7d54t_.log`）。
- 独立黑盒：构建二进制 `f2-build-p_n13kfb.log`；`python3 /tmp/p04-lead.oBJofknR/lead-check.py /tmp/p04-relay-blackbox/cardmind-relay` PASS（坏身份 seed byte 5 与末字节均正常非零退出、恢复重启、DNS/allowlist、HEAD 405、SIGTERM 与敏感值不泄漏；`f2-leadcheck-0a64f3eh.log`）；`/tmp/p04-relay-blackbox` 驱动 `BLACKBOX PASS ALL`（`f2-blackbox-d3koyxjy.log`）。
- 约束：不改写既有历史；只动原 scope；未改 CardMind、许可服务、旧 Rust/旧文档内容、主机配置、task.md 与 reviewer.md；未 push/部署/外测。

## 8. 复核三轮（公告保留用途域与配置错误信息收敛）

- 状态：已完成。
- 第四次独审反馈：`/dns/relay.onion/tcp/443/tls/ws` 与 `/dns/relay.alt/tcp/443/tls/ws` 实际启动成功（healthz 200），违反公告仅公网形态；配置错误信息会回显未知/重复字段名，与文档“错误信息不包含配置内容”不一致并可能泄露用户输入。
- 开始提交（单独）：计划重开 `9261384`；进度重开 `0fa9941`。
- 公告保留用途域修复（验收标准 2）：
  - 红 `f43231e`：真实 serve CLI 测试 `TestServeRejectsAnnounceReservedUseTLDs` 覆盖 `.onion`/`.alt`（含大小写、子域）以及 `.localhost`/`.home.arpa`；`relay.onion`/`relay.alt` 等 6 个用例仍被接受并持续运行（`code=-1 timedOut=true`），同时收紧原公告拒绝断言要求主动 `code > 0`；日志 `f3-announce-red-5ij1uevr.log` exit 1。
  - 绿 `69c5ace`：在保留用途 TLD 集合加入 `onion`、`alt`（保留 `.example` 占位、不外部解析）；真实 serve CLI 全部主动非零拒绝；日志 `f3-announce-green-hwpwr582.log` exit 0。
  - 重构/补测 `627d315`：`isPrivateTLD` 重命名为 `isReservedTLD` 并以 `invalidTLD` 语义覆盖保留域；`internal/config` 增加 `.onion`/`.alt`（大小写、深层子域）、`.localhost`、`.home.arpa` 拒绝边界与 `example`/`com` 仍允许的断言；日志 `f3-announce-refactor-unit-z8vtr9ma.log`、`f3-announce-refactor-int-upu67qvb.log` exit 0。
- 配置错误信息收敛：
  - 红 `7f82415`：真实 serve CLI 测试 `TestStrictConfigErrorsDoNotEchoFieldNames` 在未知顶层字段名、未知 `limits` 字段名、重复字段名中放入合成标记；旧实现把标记回显到 stderr（`unknown/duplicate config field "..."`）；日志 `f3-err-red-l5h18sti.log` exit 1。
  - 绿 `262c94d`：未知字段与重复字段错误改为固定 `unknown config field` / `duplicate config field`，不回显用户字段名或值，保持主动非零拒绝；日志 `f3-err-green2-j8xjd67u.log`、`f3-err-unit2-7pdtp8n2.log` exit 0。
  - 补测 `07841ca`：`internal/config` 单元测试锁定固定文案并验证四种字段名标记不回显；日志 `f3-err-refactor-unit-pxzjjtuz.log`、`f3-err-refactor-int-9tdr38l9.log` exit 0。
- 现状文档：`e2503e8` 更新 `docs/go-relay.md`：公告仅做语法与保留用途域校验、不做外部 DNS 解析且语法通过不代表已注册/可解析/公网可达；列出 `.onion`/`.alt` 等并保留 `.example`；错误信息说明收窄为不回显未知/重复字段名、字段值或密钥，仅对缺失/类型错误提示固定 schema 字段名。
- 结构判据（所有命令经 `/tmp/p04-lead.oBJofknR/run`，180 秒硬超时；工具版本不变；命令同第 7 节）：
  - 改动前完整基线（4a9f181）：crapper exit 0 最差 8.2（`f3-base-crap-3_cjvgk7.log`）；dryer exit 0 无重复（`f3-base-dry-s2wm8ydl.log`）；mutator 全部 100% 零存活零未覆盖 250/250：config 136、identity 53、metrics 12、handler 1、acl 1、directional 5、gater 6、resources 0、service 8、tracer 2、main 26（`f3-base-mut-*.log`）。
  - 公告最小实现后基线（69c5ace）：crapper exit 0 最差 8.2（`f3-annbase-crap-4_spfd9v.log`）；dryer exit 0 无重复（`f3-annbase-dry-302vqcd5.log`）；mutator config 136/136（`f3-annbase-mut-config-zyt4o_ug.log`）。
  - 错误收敛最小实现后基线（262c94d）：crapper exit 0 最差 8.2（`f3-errbase-crap-av0b3wgo.log`）；dryer exit 0 无重复（`f3-errbase-dry-92z4dx6d.log`）；mutator config 136/136（`f3-errbase-mut-config-vrphq5w4.log`）。
  - 最终（07841ca）：crapper exit 0 最差 8.1（`f3-final-crap-hfzsntuo.log`）；dryer exit 0 无重复（`f3-final-dry-tz0p4g7x.log`）；mutator 250/250 全 100% 零存活零未覆盖：config 136/136、identity 53/53、metrics 12/12、handler 1/1、acl 1/1、directional 5/5、gater 6/6、resources 0、service 8/8、tracer 2/2、main 26/26（`f3-final-mut-*.log`）。
- 全量门禁（`bash /tmp/p04-lead.oBJofknR/full f3full`，每条 180 秒硬超时，均 exit 0）：
  - `go test -mod=readonly -count=1 -timeout=170s -v ./...` exit 0，7 包全通过（`f3full-go-wqpxs4u0.log`）；`go vet ./...` exit 0（`f3full-vet-fkrv4ndh.log`）；`go mod verify` all modules verified（`f3full-mod-vt56jlu4.log`）；`gofmt -l` 空（`f3full-fmt-9xevwve9.log`）；`git diff --check` exit 0（`f3-diff-check-vdtv7m4r.log`）；`git diff --check 5cdde08..HEAD` exit 0（`f3-diff-base-t7cs7pio.log`）。
  - `cargo test --locked --all-features` 43 项通过（30+5+3+5、无跳过；`f3full-rust-bgty7cpb.log`）；`cargo fmt --check` exit 0（`f3full-rustfmt-q2rjtled.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings` exit 0（`f3full-clippy-yg5g_i2h.log`）。
- 独立黑盒：构建 `f3-build-6i0a2wn2.log`；`python3 /tmp/p04-lead.oBJofknR/lead-final-check.py /tmp/p04-relay-blackbox/cardmind-relay` PASS（含 `.onion`/`.alt`/`.localhost`/`.home.arpa` 主动非零拒绝、坏身份、HEAD 405、SIGTERM；`f3-leadfinal-ak0f2jd8.log`）；`lead-check.py` PASS（`f3-leadcheck-c9bl631h.log`）；`/tmp/p04-relay-blackbox` `BLACKBOX PASS ALL`（`f3-blackbox-qq1t4jrn.log`）。
- 约束：不改写既有历史；只动原 scope；未改 CardMind、许可服务、旧 Rust/旧文档内容、主机配置、task.md 与 reviewer.md；未 push/部署/外测。

## 9. p04-probe（分机验收工具与 WSS 反代实测）

- 状态：已完成（含返修轮：保留原始 `ConnState` 字段与断线关闭通道语义；仅本机回环 + 本机独立 TLS 终止精确 `/` Upgrade 反代等效验收）。
- 绑定：支撑 CardMind `P0-4` 本地验收；P0-4 第 6 项真实跨网/外部中继仍为未开始/阻塞，不用本机回环等效结果替代；不修改 CardMind。
- 范围：`cmd/relay-probe/`、`internal/probe/`、`integration/probe/`、`docs/go-relay-probe.md`、`docs/go-relay-plan.md`、`docs/go-relay-progress.md`、`README.md`、`.gitignore`、`go.mod`、`go.sum`（实际未改 `.gitignore`、`go.mod`、`go.sum`）。
- 开始计划/进度：计划见 `docs/go-relay-plan.md` 第 7 节；开始文档单独提交 `7ab0a88`。最终状态由本文件最后的单独进度提交记录。
- 结构工具：`.pipeline/tools/` 并排 crapper `fdd0c01387e4211c74b23c2cdd11c06d90883838`、dryer `ad371d460854b937039410d2c3889a4da94a753a`、mutator `264dc965fa79b60942018143e7e323b517635a69`；Python 3.15，`.venv` 实体目录，`tree-sitter-language-pack<2`（1.29.0），解析器缓存含 Go；工具源码/.venv/.metrics 不进提交，`.metrics` 已清理。
- 改动前结构基线（main@2db7b49，既有 `internal cmd`）：crapper exit 0 最差 8.064（`p04-base-crap-bl5voi8s.log`）；dryer exit 0 无重复（`p04-base-dry-b5bk6qbn.log`）。
- 首次完整实现后结构基线（重构前 `internal cmd`，涵盖新 probe 包）：crapper `--threshold 10 internal cmd` exit 2，最差 420.0（`validateEndpointArgs` 0 覆盖，日志 `p04-crap1-c1o6x6b8.log`）；dryer `--threshold 0.8 internal cmd` exit 0 但报告 3 个重复候选（config/relayaddr 的保留域与数字判断、两个 cmd 的 keygen/init 结构，日志 `p04-dry1-qmjmy_gk.log`）。
- 最终结构判据（全部命令经 180 秒硬超时、`GOPROXY=off`、cwd 为工作树根）：
  - crapper `--threshold 9.99 internal cmd` exit 0，最差 8.1042（`dialReceiveAndEcho` CC8 88.2%；`parseJSONObject` 8.064；均严格 < 10；日志 `p04-str-final3-crap.log`）。
  - dryer `--threshold 0.8 internal cmd` exit 0，`No duplicate candidates found.`（日志 `p04-str-final3-dry.log`）。
  - mutator `--no-coverage --mutate-all --max-workers 4 --timeout-factor 2 --test-command "go test -mod=readonly -count=1 -timeout=30s ./internal/probe"`（主入口用 cmd+internal）逐文件终态：cmd/relay-probe/main.go 26/26；args.go 46/46；exchange.go 70/70；gater.go 53/53；relayaddr.go 88/88；reservation.go 73/73；session.go 46/46；execute.go 25/25；host.go 4/4；output.go 1/1；tls.go 2/2；watch.go 8/8；合计 442/442 全部杀死，0 存活 0 未覆盖，score 100%（日志 `p04-mut-main3.log`、`p04-mut-args2.log`、`p04-mut-exchange-final2.log`、`p04-mut-gater2.log`、`p04-mut-relayaddr3.log`、`p04-mut-reservation3.log`、`p04-mut-session-final2.log`、`p04-mut-execute3.log`、`p04-mut-execute2.log`）；初始基线主入口曾 1 存活（`args[1:]` 索引变异，`p04-mut-test-main.log`），由 `cliArgs` 单测与最终运行关闭。
- 红绿链与提交（main@2db7b49 之上）：
  - 开始：`7ab0a88`。
  - 验收标准 1：红 `8f94523` → 绿 `8269b47` → 补测 `8cfeb1d`；日志 `p04-c1-red-4xcyfper.log`、`p04-c1-green2-qvhga9hj.log`、`p04-c1-unit-vunedufc.log`。
  - 验收标准 2：红 `02410dd` → 绿 `5b970cf` → 补测 `8cf3051`；日志 `p04-c2-red-ss144m6k.log`、`p04-c2-green-p6s1sqhv.log`、`p04-c2-unit3-r6swg7h1.log`。
  - 验收标准 3：红 `32574a6`（测试绑定修正 `e61df36`）→ 绿 `c8e9b1d` → 补测 `8b48990`；日志 `p04-c3-red2-o8g21kml.log`、`p04-c3-green2-ryqnyx7k.log`、`p04-c3-unitall-4xkcsdxp.log`。
  - 验收标准 4：红 `e4eb0ff`（断言修正 `74bbccf`）→ 绿 `5d5c947` → 补测 `dc63bb5`；日志 `p04-c4-red-uu8ud2qc.log`、`p04-c4-green3-9bwu_y53.log`、`p04-c4-unit6-1ck363ko.log`。
  - 验收标准 5：红 `e719167`（编译修正 `f4a9a6f`）→ 绿 `e94d3d0` → 补测 `f7f0fd2`；日志 `p04-c5-red2-50974wbq.log`、`p04-c5-green-1nzh7oy6.log`、`p04-c5-unit-w9_2l6z2.log`。
  - 结构重构/增强与收尾：`bfbf491`（拆分端点流程、补充内部测试）、`1d2fac1`（降低复杂度、补充门禁/边界/变异测试）、`3ff80b3`（`docs/go-relay-probe.md` 与 README 索引）、`572b610`（final-ack 与交换流有序关闭修复，修复全量并发下丢最终帧问题）、`5a1341d`（final-ack/关闭边界单测）、`c831c15`（文档补 final-ack 说明）。
- 全量门禁（每条 180 秒硬超时）：
  - `go test -mod=readonly -count=1 -timeout=170s -v ./...` exit 0，10 个包全通过（`p04-final-go-lok0c8nz.log`）；`go vet ./...` exit 0（`p04-final-vet-piew0s1q.log`）；`go mod verify` all modules verified（`p04-final-mod-_a7r9rz7.log`）；`gofmt -l` 空（`p04-final-fmt-9i9wxt2v.log`）；`git diff --check` exit 0（`p04-final-diff-5vjk3hza.log`）。
  - `cargo test --locked --all-features` 43 项通过（30+5+3+5，无跳过；`p04-full-rust-y9omdjck.log`）；`cargo fmt --check` exit 0（`p04-full-rustfmt-a32kxfxz.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings` exit 0（`p04-full-clippy-wl4x_ka4.log`）。
- 独立入口黑盒：构建服务与探针到临时目录后运行 `/tmp/p04-lead.oBJofknR/lead-wss.py` PASS（`p04-final-lead-wss-xkaoumew.log`：`PASS loopback TLS, path /, SNI, 101 2 reservations 1.0 forwarded 1.0 relay bytes 19312.0`，两端 `reaped ... 0`，stdout 含 `path:/p2p-circuit`、`limited:true`、`transport:p2p-circuit`、`security:/noise`、`listen_addrs:[]`）；服务复验 `/tmp/p04-lead.oBJofknR/lead-final-check.py` PASS（`p04-final-lead-check-y6brhsyp.log`）。
- 边界：本轮已验证本机回环真实独立进程、本机 TLS 终止精确 `/` Upgrade 反代等效、voucher/公告/门禁/受限交换/指标/无泄漏/失败路径与旧测试回归；**未做**真实 nginx/生产反代、真实双异网、公网 DNS/TLS 443 部署与长期运行；P0-4 外部跨网项仍未开始。占位域名仅 `relay.example.com`。
- 完成进度由本文件最后的单独提交记录。

## 10. p04-probe 返修轮（已完成）

- 状态：已完成。本轮继续修复，任务描述 `.pipeline/task.md` 不变，验收标准不放宽；独立审查发现的两处问题均先红后绿并重构、文档与测试真实一致。
- 开始提交（单独）：计划重开 `8990573`；进度重开 `8a5dc6c`。完成计划状态 `ef0bb0f`；完成进度由本文件最后的单独提交记录。
- 修复一：输出原始 `ConnState` 字段
  - 红 `2b1962c`：`TestResultEventSerializesRawConnStateFields` 序列化 round-trip/emitResult 缺 `connstate_transport`/`connstate_security` 失败（`p04r-red1-unit-i6gjsn77.log`）；真实两端 `TestRelayOnlyProbeForwardingJSONMetricsAndNoLeak` 监听端 `connstate_transport = <nil>` 失败（`p04r-red1-int-j8dqphlt.log`）。
  - 绿 `ba95750`：`Outcome`/`ResultEvent` 增加原样复制的 `connstate_transport` 与 `connstate_security`；现有 `transport:"p2p-circuit"`、`security:"/noise"` 字段名称与逻辑含义保留。真实两端实测字段：listen 逻辑 `transport=p2p-circuit`、`security=/noise`，原始 `connstate_transport=tcp`、`connstate_security=/noise`；dial 逻辑相同，原始 `connstate_transport=p2p-circuit`、`connstate_security=""`（JSON 保留空字符串字段）。日志 `p04r-green1-unit-t1xls4p_.log`、`p04r-green1-int-7wlu9ifn.log`。
  - 补测 `14404ea`：覆盖 `validateDialConnection` 错误分支；绿后首次 session mutator 为 46/47、1 存活（`p04r-sgreen-mut-session-noub731m.log`），补测后 47/47（`p04r-sbase-mut-session-ysnrak4n.log`）。
  - 重构 `5795443` + `e3c9d9b`：引入 `verifiedConn` 区分逻辑与原始字段、共享 `verifiedConnFor`、消除 dryer 重复候选；中间 `p04r-sref-dry-uihqfua2.log` 曾报 0.83 重复、`p04r-sref2-dry-x8232e0q.log` 0.82，最终 `p04r-sref3-dry-00f2k0_m.log` 无重复；重构后 `p04r-sref3-mut-session-_8l041k6.log` 47/47 与基线一致。
  - 文档 `6211691`：更新 `docs/go-relay-probe.md` 与计划字段说明，明确 `transport` 是经 multiaddr 与 `ConnState` 验证的逻辑电路路径、`security` 是 host 仅 Noise 配置并由入站安全状态验证的协商配置，不能冒称 outbound 原始 `ConnState.Security`；原始字段为权威实测。
- 修复二：断线监听关闭通道（该 mutation 修复是测试覆盖既有断线行为）
  - 红 `a681a5b`：新增测试验证收到事件后读取返回 `ok=false`（旧实现容量 1 缓冲发送值、不关闭导致失败），无消费者时不得阻塞，取消/非 relay 事件仍不关闭，订阅关闭不泄漏；红日志 `p04r-wred-test-oy23tz94.log`。
  - 绿 `62ed19e`：`make(chan struct{})` 无缓冲并在匹配断线事件分支 `close(lost)`，仅事件分支关闭；日志 `p04r-wgreen-test-7m_q18xl.log`，绿基线 `p04r-wgreen-mut-watch-hrpo6_jl.log` 7/7、0 存活 0 未覆盖。
  - 重构 `5eb65e4`：提取 `watchRelayEvents`，更新注释；日志 `p04r-wref-test-y9y5sya9.log`、`p04r-wref-mut-watch-q4wz0do0.log` 7/7 与基线一致；文档 `7e01f04` 说明断线通知语义。
- 结构判据记录（全部经 `/tmp/p04-lead.oBJofknR/run`，180 秒硬超时，`GOPROXY=off`，作用域 `cmd/relay-probe internal/probe`）：
  - 改动前完整基线（`d4028bf`）：crapper exit 0 最差 8.1（`p04r-base-crap-f24h79lq.log`）；dryer exit 0 无重复（`p04r-base-dry-mx13pzee.log`）；mutator 442 sites、441 杀死、1 存活（watch 7/8，`1 -> 0`）、0 未覆盖；非 watch 434 sites 零存活零未覆盖（`p04r-base-mut-*.log`）。
  - 改后重测：session 最小实现+补测 47/47；session 重构后 47/47；execute 25/25（`p04r-sref-mut-execute-_imrzoj_.log`）；output 1/1（`p04r-sref-mut-output-gzjjtwod.log`）；watch 最小实现 7/7 与重构后 7/7（`p04r-wgreen-mut-watch-hrpo6_jl.log`、`p04r-wref-mut-watch-q4wz0do0.log`）。
  - 最终完整（`5eb65e4`/`ef0bb0f` 代码树，全部目标 Go 文件逐文件）：crapper exit 0 最差 8.1（严格 < 10，`p04r-final-crap-_ldxoc3k.log`）；dryer `--threshold 0.8` exit 0，`No duplicate candidates found.`（`p04r-final-dry-9jb3gyvi.log`）；mutator 442/442 全部杀死、0 存活 0 未覆盖：main 26/26、args 46/46、env 0、exchange 70/70、execute 25/25、gater 53/53、host 4/4、output 1/1、relayaddr 88/88、reservation 73/73、session 47/47、tls 2/2、watch 7/7（`p04r-final-mut-*.log`）。相对旧基线总量不变（442），watch 8→7、session 46→47，全部杀死。
- 全量门禁（每条 180 秒硬超时，均 exit 0）：
  - `go test -mod=readonly -count=1 -timeout=170s -v ./...` 10 个包全通过（`p04r-full-gotest-tbd0ywzx.log`）；`go vet ./...` exit 0（`p04r-full-vet-f3vc53i1.log`）；`go mod verify` all modules verified（`p04r-full-mod-navvvff0.log`）；`gofmt -l` 空（`p04r-full-fmt-1lwbk1_u.log`）；`git diff --check` exit 0（`p04r-full-diff-lj1oacjc.log`）。
  - `cargo test --locked --all-features` 43 项通过（30+5+3+5，无跳过；`p04r-full-rust-f9lc7mvu.log`）；`cargo fmt --check` exit 0（`p04r-full-rustfmt-gofu4qk2.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings` exit 0（`p04r-full-clippy-ot2as32l.log`）。
- 独立黑盒自验（使用本次新构建的服务与探针二进制）：
  - `/tmp/p04-lead.oBJofknR/lead-wss.py` PASS：`PASS loopback TLS, path /, SNI, 101 2 reservations 1.0 forwarded 1.0 relay bytes 19312.0`，所有子进程 `reaped ... 0`；两端真实输出原始字段：listen `"transport":"p2p-circuit","security":"/noise","connstate_transport":"tcp","connstate_security":"/noise"`，dial `"transport":"p2p-circuit","security":"/noise","connstate_transport":"p2p-circuit","connstate_security":""`；输出无载荷/私钥/voucher 泄漏（`p04r-full-leadwss-_u6oiv37.log`）。
  - `/tmp/p04-lead.oBJofknR/lead-final-check.py` PASS（身份、重启、DNS、白名单、HTTP、SIGTERM，全部 reaped；`p04r-full-leadfinal-teduyjj_.log`）。
  - `/tmp/p04-relay-blackbox`：直接从模块目录运行 `go run . <service>` 得到 `BLACKBOX PASS ALL`（`p04r-full-blackbox-rw33wweu.log`）；先前直接 `go run /tmp/p04-relay-blackbox` 被 Go 以 outside main module 拒绝（命令路径形态限制，非测试失败，`p04r-full-blackbox-n8i2_94a.log`）。
- 清理与约束：`.metrics/`、工作树 `target/` 与临时二进制目录已清理；保留 `.pipeline/tools/` 与主树共享 `target` 构建缓存；无残留子进程；只动原 scope（`internal/probe/`、`integration/probe/`、`docs/go-relay-plan.md`、`docs/go-relay-probe.md`、`docs/go-relay-progress.md`），未改 `task.md`、旧 Rust/旧文档、CardMind、主机配置；未 push/部署/外测。最后完成进度单独提交后工作区干净。

## 11. p04-probe 复开返修轮二（已完成）

- 状态：已完成。`task.md` 任务描述不变，验收标准不放宽；修复独立复验 `probe-review2` 的两项阻断（交换流实际连接的 `ConnState` 来源与公开 DNS 参数测试隔离）。
- 续干起点：分支 `p04-probe`，HEAD `4ae7588`，工作区干净；旧 `executor.md`/`reviewer.md` 已清理；计划见 `docs/go-relay-plan.md` 第 7.7 节。
- 开始提交（单独）：计划重开 `75c5c74`；进度重开 `cf3a1ac`。完成计划提交 `c8ece72`；完成进度由本文件最后单独提交记录。
- 改动前结构基线（`4ae7588` 代码树，作用域 `cmd/relay-probe internal/probe`，全部 `GOPROXY=off`、180 秒硬超时、sandbox 限回环）：
  - crapper `--threshold 9.99` exit 0，`.metrics/crap.edn` 核查最差 8.1042（`dialReceiveAndEcho` CC8 覆盖率 88.2353%，严格 < 10；`p04r2-base-crap-6myx7sed.log`）。
  - dryer `--threshold 0.8` exit 0，`No duplicate candidates found.`（`p04r2-base-dry-xpqg4cue.log`）。
  - mutator `--no-coverage --mutate-all` 逐文件全目标：session 47/47、watch 7/7、args 46/46、exchange 70/70、execute 25/25、gater 53/53、host 4/4、main 26/26、output 1/1、relayaddr 88/88、reservation 73/73、tls 2/2、env 0；合计 442 sites，442 杀死、0 存活、0 未覆盖（`p04r2-base-mut-*.log`）。
- 修复一：DialSession 以实际交换流 `stream.Conn()` 校验并取值
  - 红 `54f29d0`：fake host/stream 让 `ConnsToPeer` 候选连接与交换流 `stream.Conn()` 在 security、remoteAddr、peer、limited、path、transport 上不同；旧实现忽略实际流、返回候选值且 err=nil，7 个子用例行为失败（`p04r2-red-session-unit-etfozqjk.log`）。
  - 绿 `1dd094a`：`h.NewStream` 后对 `connInfoFrom(stream.Conn(), expected)` 做 `validateExchangeConn(info, false)`，Outcome 原始字段取自实际流连接；保留 `ConnsToPeer` 连接个数与路径基本检查，候选连接与实际流不一致时失败；校验失败 `stream.Reset()`。定向与 internal/integration 测试通过（`p04r2-green-session-unit-dw696paa.log`、`p04r2-green-session-int-1w_symwf.log`）；绿后 crapper 最差仍 8.1042、dryer 无重复、session mutator 53/53（`p04r2-green-crap-1xp4yzvj.log`、`p04r2-green-dry-_lc9gr09.log`、`p04r2-green-mut-session-7_xbq8iy.log`）。
  - 补测 `5c0bff3`：覆盖 DialSession 连接失败、候选计数错误、建流失败、交换失败路径，并断言校验失败必须 reset 且不 close；session mutator 53/53（`p04r2-supp-session-unit-xg437gyq.log`、`p04r2-supp-mut-session-s40milgk.log`）。
  - 重构 `327251d`：拆出纯输入校验 `validateDialConns(candidate, actual)`，行为不变；session mutator 53/53、dryer 无重复（`p04r2-ref-session-unit-wj4uf6oz.log`、`p04r2-ref-mut-session-j6yopblb.log`、`p04r2-ref-dry-*.log`）。
  - 文档 `ff00e36`：`docs/go-relay-probe.md` 明确 `connstate_*`、`path`、`limited` 取自承载交换协议的实际流 `stream.Conn()`，保留候选基本检查并在不一致时失败；原有 `transport`/`security` 逻辑语义不变；计划 7.2 同步。
- 修复二：公开 DNS 参数测试不再触发外部解析/网络
  - 改测试前旧版本风险证据：旧 CLI 相同参数（有效 keyA/peerB + 有效公网 DNS WSS）在 sandbox 限回环 + `GODEBUG=netdns=go+2` 下输出 `hostLookupOrder(relay.example.com) = files,dns` 后连接失败退出 1（`p04r2-dns-ev-cli-wxz13byz.log`，出站被拒、0.02s）；旧子测试同 sandbox 通过（`p04r2-oldtest-sandbox-5g_8c6hn.log`）。
  - 隔离 `1af7dd8`：`flags_test.go` 该用例改用有效公网 DNS WSS 参数但 `-key` 指向缺失绝对路径，在身份加载阶段退出 1（stdout 空、stderr 含 `identity file unavailable`、不含 `connect relay`/`failed to dial`，<5s 且不进入 Execute）；定向测试 exit 0（`p04r2-dns-test-b7u4lpwb.log`）；同参数 `GODEBUG=netdns=go+2` 无 DNS 查询输出（`p04r2-dns-newcli-_j73ypp5.log`）。
  - 全测试扫描确认其余用例仅访问回环；除该空 key 用例外的公网 DNS 仅用于参数拒绝或纯语法解析；全量 Go 测试在 sandbox（只允许 localhost 出站）+`GODEBUG=netdns=go` 下 exit 0，10 个包通过（`p04r2-full-gotest-sandbox-9icrgzqz.log`；不声称实际抓包）。
- 改后结构判据（最终树 `ff00e36`，全部 `GOPROXY=off`、180 秒硬超时、sandbox 限回环）：
  - crapper `--threshold 9.99 cmd/relay-probe internal/probe` exit 0，`.metrics/crap.edn` 117 项最差 8.1042 严格 < 10；`DialSession` CC7 覆盖率 94.7368% CRAP 7.0071（`p04r2-final-crap-cao18i9x.log`）。
  - dryer `--threshold 0.8` exit 0，`No duplicate candidates found.`（`p04r2-final-dry-1qrhbsqw.log`）。
  - mutator `--no-coverage --mutate-all` 逐文件全目标：main 26/26、args 46/46、env 0、exchange 70/70、execute 25/25、gater 53/53、host 4/4、output 1/1、relayaddr 88/88、reservation 73/73、session 53/53、tls 2/2、watch 7/7；合计 448/448 全杀、0 存活、0 未覆盖（相对基线 442，session 47→53、+6；`p04r2-final-mut-*.log`）。
- 全量门禁（每条 180 秒硬超时，均 exit 0）：
  - `go test -mod=readonly -count=1 -timeout=170s -v ./...` 10 个包通过（`p04r2-full-gotest-7xay387m.log`）；sandbox 版本 10 个包通过（见上）；`go vet ./...` exit 0（`p04r2-full-vet-p6hklnv3.log`）；`go mod verify` all modules verified（`p04r2-full-mod-o9498moc.log`）；`gofmt -l .` 空（`p04r2-full-fmt-w58xao_o.log`）；`git diff --check` 与 `4ae7588..HEAD` diff check exit 0（`p04r2-full-diff-qg_yfhbc.log`、`p04r2-full-diff-commits-vybn7gic.log`）。
  - `cargo test --locked --all-features` 43 项通过（30+5+3+5，`p04r2-full-rust-kd0ff78_.log`）；`cargo fmt --check` exit 0（`p04r2-full-rustfmt-59t988fs.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings` exit 0（`p04r2-full-clippy-d4y6z6ru.log`）。
- 独立黑盒自验（使用当前树新构建的服务与探针二进制）：
  - `/tmp/p04-lead.oBJofknR/lead-wss.py` PASS（`p04r2-full-leadwss-nt22nra9.log`）：listen 原始 `connstate_transport=tcp`、`connstate_security=/noise`；dial 原始 `connstate_transport=p2p-circuit`、`connstate_security=""`；`path=/p2p-circuit`、`limited=true`、`transport=p2p-circuit`、`security=/noise`；输出无 payload marker、私钥或 voucher 原文（仅 `voucher_verified` 布尔字段），所有子进程 `reaped ... 0`。
  - `/tmp/p04-lead.oBJofknR/lead-final-check.py` PASS（`p04r2-full-leadfinal-fok9zalg.log`）；`/tmp/p04-relay-blackbox` `BLACKBOX PASS ALL`（`p04r2-full-blackbox-5gsptajn.log`）。
- 清理与约束：`.metrics/`、工作树 `target/`、临时 `/tmp/p04r2-lead-bin`、`/tmp/p04r2-dns-ev*`、sandbox profile/脚本已清理；保留 `.pipeline/tools/` 与共享主树 `target`；无残留进程；只动原 scope（`internal/probe/`、`integration/probe/`、`docs/go-relay-plan.md`、`docs/go-relay-probe.md`、`docs/go-relay-progress.md`），未改 `task.md`、旧 Rust/旧文档、CardMind、主机配置；未 push/部署/外测。`scope_check.js` verdict clean（outOfScope 空）；最后完成进度单独提交后工作区干净。

## 12. p04-release（受限离线部署包、模板与运维交接）

- 状态：已完成（仅限本机脚本/模板/文档与本机回环同源服务实测验收；**不是实际部署**）。真实部署、真实 nginx/`nginx -t`、真实 systemd 安装/启动、Linux 二进制运行、真实双异网/公网环境均未开始/未验证，保持未开始状态；不能声称已经上线。
- 范围：`scripts/package-release.sh`、`deploy/go/`、`integration/release/`、`docs/go-relay-deploy.md`、`docs/go-relay-plan.md`、`docs/go-relay-progress.md`、`docs/go-relay.md`、`docs/go-relay-probe.md`、`README.md`；未改 `.pipeline/task.md`、旧 Rust/旧文档内容、CardMind、许可服务、主机配置。
- 边界：仅占位域名 `relay.example.com`（`--domain` 可渲染合法公网 DNS 语法，但真实生产域名不落仓库/脚本）、合成数据、临时目录与随机回环端口、不联网/DNS 解析、不 push/部署、不安装 systemd/nginx。
- 提交链（main@e6d8bbd 之上）与红绿证据：
  - 开始计划/进度单独提交：`857659f`（计划/进度重开 p04-release 进行中；外部核验/真实 nginx/真实部署保持未开始）。
  - 验收标准 1：红 `2216613`（脚本缺失，`p04rel-red1-tests2-mzi226k7.log` exit 1）→ 绿 `63da38c`（`p04rel-green1-tests2-i2kd2qkq.log` exit 0）→ 补测/重构 `f27759d`（`p04rel-sup1-tests-57s9j_fn.log` exit 0，二进制 `-trimpath=true` 与首次目录不被覆盖校验）。
  - 验收标准 2：红 `31e7933`（systemd 模板缺实现，`p04rel-red2-tests2-dlcf7_u0.log` exit 1）→ 绿 `39c9b63`（`p04rel-green2-tests-kb_wytn0.log` exit 0）→ 补测 `9413d94`（`p04rel-sup2-tests-llzk99t3.log` exit 0，占位 PeerID 失败关闭与非回环配置守卫）。
  - 验收标准 3：红 `08a049a`（nginx map 模板缺实现，`p04rel-red3-tests-kwy77zf9.log` exit 1）→ 绿 `40f62a2`（`p04rel-green3-tests2-zc4x86xm.log` exit 0）→ 补测 `037df22`（`p04rel-sup3-tests-vb9sl92_.log` exit 0）。
  - 验收标准 4：`15874de` 写入部署交接文档与逐项一致性测试（此前红测 `p04rel-red4-tests2-u7qbnykk.log` exit 1 已实跑，失败原因部署文档缺实现）→ 补测 `aee4c5d`（`p04rel-sup4-tests-f0np9egt.log` exit 0）→ 探针私钥目录属主命令修正：红 `dda09aa`（`p04rel-red4b-tests-zlody5bl.log` exit 1，普通用户无法写入 root 属主目录）→ 绿 `dc24684`（`p04rel-green4b-tests-5g2z68r2.log` exit 0）。
  - 计划完成状态单独提交：`86cb03b`；完成进度状态由本文件最后的单独提交记录。
- 验证与门禁（均经 `/tmp/p04-lead.oBJofknR/run` 180 秒硬超时执行）：
  - `go test -mod=readonly -count=1 -timeout=170s -v ./...`：11 包通过（`p04rel-full-gotest2-ydka81pz.log` exit 0）；首跑 `p04rel-full-gotest-6okb6byk.log` exit 1 为既有 `TestCircuitTrafficLimitBoundsAndRecovers` 3 秒定时抖动（单跑 `p04rel-fail-alone-2c4jmbut.log` exit 0、复跑全量 exit 0，未改既有测试）；loopback sandbox 全量 `p04rel-sandbox-full2-4cxaxj72.log` exit 0（仅允许 localhost 网络，证明无外网/DNS 依赖）。
  - `go vet ./...` `p04rel-full-vet-nel5lxm3.log` exit 0；`go mod verify` `p04rel-full-mod-bbhflt8p.log` exit 0（all modules verified）；`gofmt -l` 空 `p04rel-full-fmt-cwhmfgpl.log` exit 0；`git diff --check` exit 0。
  - `cargo test --locked --all-features`：首跑 `p04rel-cargo-test-sp_ujgqo.log` exit 101（sccache server startup timeout），`RUSTC_WRAPPER=` 重试 `p04rel-cargo-test-retry-6crhxquy.log` exit 0（43 项：30+5+3+5）；`cargo fmt --check` `p04rel-cargo-fmt-cti0m5g6.log` exit 0；`cargo clippy --locked --all-targets --all-features -- -D warnings` `p04rel-cargo-clippy-zuzxm5w1.log` exit 0（CARGO_TARGET_DIR 共享主树 target）。
  - `scope_check.js --base main` verdict clean（outOfScope 空）；测试自建临时目录、进程与回环随机端口并清理，无残留 `/tmp/cardmind-relay-release.*` 目录与测试进程；只动任务 scope，未改 `.pipeline/task.md`、旧 Rust/旧文档、CardMind、主机配置；未 push/部署/外测。
- 已核验/未核验边界：本机已完成脚本真实执行（占位域名）、模板静态断言、解包模板配置后本机同源原生服务实测（临时回环端口，healthz/metrics/SIGTERM/重启同 PeerID）与既有本机独立 TLS 精确 `/` Upgrade 反代等效测试（`integration/probe/wss_proxy_test.go` `TestWSSProxyListenReservationReadyAndTimeout`）；**未做/保持未开始/未验证**：真实 nginx 配置与 `nginx -t`、真实 systemd 安装/启动、Linux 二进制实际运行（只做交叉构建与静态 ELF 检查）、真实双异网/跨 NAT/公网 DNS/TLS 443/系统 CA、长期运行与生产部署、外部核验（CardMind P0-4 外部跨网项仍未开始）。
