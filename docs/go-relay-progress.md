# Go 受限中继进度台账（p04）

> 状态仅使用「未开始 / 进行中 / 已完成」。本轮范围为 `p04-relay` 受限 Go 中继服务的实现自验；外部部署与真实双异网核验不在本轮。

## 1. 三轮状态

| 轮次 | 内容 | 状态 |
|---|---|---|
| p04-relay | 受限 Go 中继服务实现、验收测试、结构判据与文档（复核轮：历史重排真实转发红绿、DNS 公告 IP/数字主机校验与反代共享 IP 说明） | 进行中 |
| p04-probe | 分机验收工具与反向代理实测 | 未开始 |
| p04-release | 打包、部署模板与运维说明 | 未开始 |
| 外部核验 | 真实双异网、公网部署与外部中继实测（外部未部署、未验证） | 未开始 |

## 2. p04-relay 本轮条目

| 条目 | 本轮实现自验/后续核验 | 状态 |
|---|---|---|
| 计划与开始进度文档单独提交（49d0f29） | 本轮实现自验 | 已完成 |
| 验收标准 1：init 身份、不可覆盖、重启同 ID、坏身份拒启 | 本轮实现自验 | 已完成 |
| 验收标准 2：严格配置与失败关闭 | 本轮实现自验 | 已完成 |
| 验收标准 3：进程生命周期、/healthz、/metrics、管理口回环、SIGTERM | 本轮实现自验 | 已完成 |
| 验收标准 4：仅 WS 测试 host、预留公告与 voucher、白名单边界 | 本轮实现自验 | 已完成 |
| 验收标准 5：两真实 host 经 /p2p-circuit 双向数据、指标差、零落盘日志、边界说明 | 本轮实现自验 | 已完成 |
| 验收标准 6：超额预留/并发/流量/时长限制与恢复、默认资源上限 | 本轮实现自验 | 已完成 |
| 验收标准 7：原 Rust 全量测试与授权/session/旧版回归 | 本轮实现自验 | 已完成 |
| 结构判据工具安装与量数（crapper/dryer/mutator） | 本轮实现自验 | 已完成 |
| 现状文档 `docs/go-relay.md`、README 旧版标注 | 本轮实现自验 | 已完成 |
| 追加轮开始进度提交（444f429）与计划 `.test` 示例修正（ec587b0） | 本轮实现自验 | 已完成 |
| 追加轮：方向性转发字节指标（保留合计，两方向分别增量且合计正确，数据阶段只预留不变，无 payload 记录） | 本轮实现自验 | 已完成 |
| 追加轮：中继端主动外拨门禁（ConnectionGater 显式拒绝一切主动外拨，先测试） | 本轮实现自验 | 已完成 |
| 追加轮：过时进度记录更正、结构判据与全量自检重跑、完成进度单独提交 | 本轮实现自验 | 已完成 |
| 复核轮：本地历史顺序重排（真实第 5 条转发红测前移；旧尖端 ce2059b 记录在 executor.md），旧测试/内容全保留 | 本轮实现自验 | 已完成 |
| 复核轮：公告 DNS 拒绝 IP/数字主机/尾点/简写与特殊域绕过（真实 serve 入口先红后绿） | 本轮实现自验 | 未开始 |
| 复核轮：反代共享 IP 默认仅 8 预留说明（docs/plan/progress） | 本轮实现自验 | 进行中 |
| 复核轮：结构判据、全量门禁、黑盒自检与完成进度单独提交 | 本轮实现自验 | 未开始 |
| 分机验收工具与反向代理实测 | 后续核验（p04-probe） | 未开始 |
| 打包、部署模板与说明 | 后续核验（p04-release） | 未开始 |
| 真实双异网、公网部署与外部中继验证 | 后续核验（外部） | 未开始 |

## 3. 首轮红绿提交与验证证据（保留原记录）

- 验收标准 1：红 `9197ff8`（init/load 未实现）→ 绿 `caacdb5` → 重构/补测 `811d390`。
- 验收标准 2：红 `8c95050`（严格配置未实现）→ 绿 `747acea` → 重构/补测 `811d390`。
- 验收标准 3：红 `901e1e5`（服务未监听，healthz 超时；metrics/handler 空）→ 绿 `47345f6` → 重构 `76d79d9`。
- 验收标准 4：红 `a88c1a5`（relay 协议未启动、ACL 拒绝全部、tracer 空）→ 绿 `f9546cd` → 重构 `0a8d25c`。
- 验收标准 5：原提交 `e089b83` 的转发行为测试直接 PASS，仅 `docs/go-relay.md` 文档检查失败；按审查结论不将该文档失败算作功能红灯（真实行为缺口改在追加轮以真实入口失败测试覆盖）。文档补齐提交为 `989c351`。
- 验收标准 6：红 `a3cca0c`（`TestServiceEnforcesConnectionLimit` 失败：max_connections=1 时第二连接成功；`c6-red-verify-_c28vwdr.log`）→ 绿 `94a58a8` → 映射测试 `534e907`。
- 验收标准 7（预走已成立，回归）：`cargo test --locked --all-features` 43 项通过（30+5+3+5）。
- 文档与测试环境：初始 `49d0f29`；README 旧版标注 `d7cd408`；旧文档/旧配置/旧部署文件未改；代理环境隔离 `99c0a7d`；上一轮完成提交 `78f79db` 保留在历史中，未改写历史。

## 4. 追加轮（审查退回后，同一描述原分支追加）

- 原缺陷：转发字节只有合计，无法区分两个方向；中继 host 未显式禁用主动外拨，默认 AutoNAT 客户端等子系统存在外拨风险；计划示例仍写会被配置拒绝的 `.test` 域；进度里把 `e089b83` 的文档失败误记为 criterion 5 功能红灯。
- 开始/修正提交：计划占位域改为 `relay.p04.example` 并补充追加轮要求（`ec587b0`）；重新打开进度并更正过时记录（`444f429`）。
- 真实入口红灯（`3998f56`，亲眼实跑，日志 `followup-red-kc5uv6ez.log`）：
  - `TestForwardedBytesDirectionalMetricsRealHosts` 失败：`metrics missing cardmind_relay_forwarded_bytes_source_to_destination_total`（真实双 host 经服务 /metrics 读取，旧实现只有合计）。
  - `TestServiceHostBlocksOutboundDials` 失败：`relay host dialed outbound to ...`（服务 host 直接连接监听目标，未安装拒绝外拨的 ConnectionGater）。
- 最小实现绿灯（`9cb438a`，日志 `followup-green-oolhtdyq.log`）：保留 `cardmind_relay_forwarded_bytes_total`，新增 `cardmind_relay_forwarded_bytes_source_to_destination_total` 与 `cardmind_relay_forwarded_bytes_destination_to_source_total`（服务端包装 hop/stop 流，在复制阶段按写入方向计数，两方向之和与合计一致）；服务 host 显式安装 `outboundBlockingGater`（拒绝 `InterceptPeerDial`/`InterceptAddrDial`/出站 `InterceptSecured`，放行入站）；更新现状文档指标与门禁说明（`43f4f19`）。
- 重构/补测（`9b3288c`）：新增 directional/gater 单元测试覆盖复制阶段门控与门禁策略；全量测试通过（`followup-refactor-test-xzwxwrlq.log`）。
- 结构判据：基线（`9cb438a`）crapper exit 2 worst 12.0（`stopDirectionStream.SetDeadline` 覆盖率 0），dryer 无重复；mutator gater 60%（2 存活/1 未覆盖）、directional 5 未覆盖；补测后最终：crapper exit 0（`followup-final-crap-e9u7cg6n.log`）、dryer exit 0 无重复（`followup-final-dry-0breu6sn.log`）、mutator 全 100% 零存活零未覆盖：config 127/127、identity 45/45、metrics 12/12、acl 1/1、tracer 2/2、service 8/8、gater 6/6、directional 5/5、cmd 26/26（manage/resources 0 sites；`followup-final-mut-*.log`）。
- 最终全量门禁（均经 `/tmp/p04-lead.oBJofknR/run`，硬超时 180 秒）：`go test -mod=readonly -count=1 -timeout=170s ./...` exit 0（`followup-go-test-_618burs.log`）；`go vet ./...` exit 0（`followup-go-vet-fux2zdqg.log`）；`go mod verify` all modules verified（`followup-go-verify-nknvd60q.log`）；`gofmt -l` 空（`followup-gofmt-0g4svt7p.log`）；`git diff --check` exit 0（`followup-diff-check-8_bgdr_s.log`）；`cargo test --locked --all-features` 43 项通过（`followup-cargo-test-x4lcitc8.log`）；`cargo fmt --check` exit 0（`followup-cargo-fmt-87e6w0ul.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings` exit 0（`followup-cargo-clippy-lc16zk7p.log`）。
- 独立黑盒驱动（`/tmp/p04-relay-blackbox`，更新合计=两方向之和检查后重跑）：`BLACKBOX PASS ALL`，exit 0（`followup-blackbox-run-b4mbv2p4.log`、`followup-blackbox-build-z9c8ql1k.log`）。
- 完成提交：计划状态完成 `ea74a7a`；进度完成提交为本文件最后一笔单独提交。

## 4.1 复核轮（历史重排与第 5 条真实红绿）

- 旧尖端保留记录：重排前本地 `p04-relay` 尖端为 `ce2059b`（原第一轮完成链 `... f9546cd → 0a8d25c → e089b83 → 989c351 ... ce2059b`）；因 `e089b83` 的转发测试在原顺序中已直接 PASS（仅文档失败），按审查要求不把该文档失败当第 5 项红灯，也未改写或伪造原证据；在本地未共享分支重排顺序，旧事实与旧日志保留说明于 executor.md。
- 新链（真实转发红绿）：`5d6eb46` 之后为 `a430793`（真实验收测试前置：真实双 host 经服务预留与转发；因上游 HOP 协议未提供而失败，日志 `rebase2-red-forwarding-c8xkcmc5.log`）→ `e37a2c9`（同一上游 `relay.New` 链路同时转绿第 4、5 项，含原 `f9546cd` 与 `0a8d25c` 生产代码，Go 全量绿 `rebase2-green-c4c5-iq3_3gkz.log`）→ `d76cc07` 文档红 → `f05f323` 文档绿；后续资源上限/追加轮提交相应重放树内容一致（`git diff` 与新链 `003f74c` 与旧尖端树一致）。
- 反代共享 IP：默认 `max_reservations_per_ip = 8`；反代后所有客户端共享代理 IP（回环），默认仅 8 个预留。已在计划与现状文档特别说明，p04-probe 反代实测与部署须按需显式调高上限。
- DNS 公告校验（复核轮）：待先红后绿（真实 serve 入口验证 `/dns/127.0.0.1`、`/dns4/127.0.0.1`、`/dns/192.168.1.10`、`/dns/8.8.8.8`、数字末标签/简写/尾点/特殊域等均失败关闭）。

## 5. 边界与后续核验

- 已验证：本机回环真实独立进程与真实仅 WebSocket、Noise 安全层 host；预留公告/voucher/白名单边界、受限连接、分方向转发字节计数与合计一致、数据阶段预留指标不变、无 payload/票据/私钥日志或落盘；超额预留/并发/流量/时长/连接上限有界并可恢复；中继 host 主动外拨被 ConnectionGater 拒绝；旧 Rust 43 项全绿。
- 未声称/未覆盖：不抓取中继线字节、不读中继进程内存、不做内核/磁盘取证；不覆盖真实双异网、公网 DNS/TLS 终止、反向代理、长期运行与部署后验证；外部未部署、未验证，留给后续 p04-probe、p04-release 与外部核验。
- 约束遵守：仅本工作树修改与提交；未改 CardMind、许可服务、旧 Rust/旧文档内容、主机配置；未改 reviewer.md；未连接生产或外部测试；未 push；未改写或伪造既有历史提交。
