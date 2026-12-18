# Go 受限中继进度台账（p04）

> 状态仅使用「未开始 / 进行中 / 已完成」。`p04-relay` 已完成；当前轮次为 `p04-probe`（分机验收工具与 WSS 反代等效实测，复开进行中；仅本地验收）。外部部署与真实双异网核验不在本轮，P0-4 外部跨网项仍未开始。

## 1. 三轮状态

| 轮次 | 内容 | 状态 |
|---|---|---|
| p04-relay | 受限 Go 中继服务实现、验收测试、结构判据与文档（含复核三轮：公告保留用途域拒绝与配置错误信息不回显字段名） | 已完成 |
| p04-probe | 分机验收工具与反向代理实测（本机等效；P0-4 外部跨网项仍未开始；返修轮进行中） | 进行中 |
| p04-release | 打包、部署模板与运维说明 | 未开始 |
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
| 打包、部署模板与说明 | 后续核验（p04-release） | 未开始 |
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

- 状态：进行中（复开返修：继续修复独立审查发现的两处问题，仅本机回环 + 本机独立 TLS 终止精确 `/` Upgrade 反代等效验收）。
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

## 10. p04-probe 返修轮（复开进行中）

- 状态：进行中。本轮继续修复，任务描述 `.pipeline/task.md` 不变，验收标准不放宽。
- 开始提交：计划重开 `8990573`；进度重开为本文件的本次单独提交。
- 返修范围：
  1. 输出保留原始 `Conn` 状态字段：`Outcome`/`ResultEvent` 增加从 `Conn.ConnState()` 原样复制的 `connstate_transport` 与 `connstate_security`，现有 `transport:"p2p-circuit"`、`security:"/noise"` 字段名称与逻辑含义保留；文档明确两者区别与权威实测来源。先提交序列化与真实两端字段的红测试，再最小实现与重构分别提交；真实两端监听侧应为 `tcp`/`/noise`，拨号侧应为 `p2p-circuit`/空。
  2. 断线监听：`WatchRelayDisconnect` 的通知通道改为无缓冲并仅在匹配的 relay 断线事件分支 `close(lost)`；取消与非 relay 事件不假报断线，订阅关闭不泄漏。该 mutation 修复是对既有断线行为的测试覆盖：旧实现为容量 1 缓冲发送，变异为 0 后测试未验证通道关闭语义；先提交真实失败测试（收到事件后读取返回 `ok=false`、无消费者不阻塞、取消/非 relay 不关闭），再实现绿与重构分别提交，并重跑 `watch.go` 变异测试要求 0 存活 0 未覆盖。
- 本轮改动前完整结构基线（`d4028bf`，作用域 `cmd/relay-probe internal/probe`，工具路径与锁定版本同第 9 节，全部 `GOPROXY=off`、180 秒硬超时）：
  - crapper `--threshold 9.99 cmd/relay-probe internal/probe` exit 0，最差 8.1（`dialReceiveAndEcho`，日志 `p04r-base-crap-f24h79lq.log`）。
  - dryer `--threshold 0.8 cmd/relay-probe internal/probe` exit 0，无重复候选（`p04r-base-dry-mx13pzee.log`）。
  - mutator `--no-coverage --mutate-all --max-workers 4 --timeout-factor 2 --test-command "go test -mod=readonly -count=1 -timeout=30s ./internal/probe"`（`cmd/relay-probe/main.go` 的测试命令加 `./cmd/relay-probe`）逐文件：main 26/26、args 46/46、env 0、exchange 70/70、execute 25/25、gater 53/53、host 4/4、output 1/1、relayaddr 88/88、reservation 73/73、session 46/46、tls 2/2 均全杀；`watch.go` 7/8（1 存活：`make(chan struct{}, 1)` 的 `1 -> 0`，日志 `p04r-base-mut-watch-j5pyuif2.log`）；合计 442 sites，441 杀死、1 存活、0 未覆盖（其中 watch 之外 434 sites 零存活零未覆盖；日志 `p04r-base-mut-*.log`）。
- 待完成：红/绿/重构提交、结构判据改后重测、全量 Go/Rust 门禁、独立黑盒与 lead 脚本自验、清理与最终完成进度单独提交。
