# Go 受限中继进度台账（p04）

> 状态仅使用「未开始 / 进行中 / 已完成」。本轮范围为 `p04-relay` 受限 Go 中继服务的实现自验；外部部署与真实双异网核验不在本轮。

## 1. 三轮状态

| 轮次 | 内容 | 状态 |
|---|---|---|
| p04-relay | 受限 Go 中继服务实现、验收测试、结构判据与文档（追加轮：方向性转发字节指标与主动外拨门禁） | 进行中 |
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
| 上一轮完成时进度单独提交与全量自检（78f79db） | 本轮实现自验 | 已完成 |
| 追加轮：方向性转发字节指标（保留合计，两方向分别增量且合计正确，数据阶段只预留不变，无 payload 记录） | 本轮实现自验 | 未开始 |
| 追加轮：中继端主动外拨门禁（ConnectionGater 显式拒绝一切主动外拨，先测试） | 本轮实现自验 | 未开始 |
| 追加轮：修正计划 `.test` 示例与过时进度记录、重跑结构判据与全量自检 | 本轮实现自验 | 进行中 |
| 追加轮重新开始进度单独提交 | 本轮实现自验 | 进行中 |
| 追加轮完成时进度单独提交 | 本轮实现自验 | 未开始 |
| 分机验收工具与反向代理实测 | 后续核验（p04-probe） | 未开始 |
| 打包、部署模板与说明 | 后续核验（p04-release） | 未开始 |
| 真实双异网、公网部署与外部中继验证 | 后续核验（外部） | 未开始 |

## 3. 红绿提交与验证证据

- 验收标准 1：红 `9197ff8`（init/load 未实现，identity 与 CLI 测试失败）→ 绿 `caacdb5` → 重构/补测 `811d390`。
- 验收标准 2：红 `8c95050`（严格配置未实现，非法/歧义/旧授权配置可被接受）→ 绿 `747acea` → 重构/补测 `811d390`。
- 验收标准 3：红 `901e1e5`（服务未监听，healthz 10 秒超时；metrics/handler 空）→ 绿 `47345f6` → 重构 `76d79d9`。
- 验收标准 4：红 `a88c1a5`（relay 协议未启动、ACL 拒绝全部、tracer 空）→ 绿 `f9546cd` → 重构 `0a8d25c`。
- 验收标准 5：原提交 `e089b83` 的转发行为测试直接 PASS，仅 `docs/go-relay.md` 文档检查失败；按审查结论不将该文档失败算作功能红灯。真实行为缺口改在追加轮以真实入口失败测试覆盖（见追加轮记录）；原文档补齐提交为 `989c351`。
- 验收标准 6：红 `a3cca0c`（`TestServiceEnforcesConnectionLimit` 失败：max_connections=1 时第二连接成功；日志 `/private/tmp/p04-lead.oBJofknR/c6-red-verify-_c28vwdr.log`）→ 绿 `94a58a8` → 映射测试 `534e907`。
- 验收标准 7（预走已成立，回归）：`cargo test --locked --all-features` 通过 43 项（30+5+3+5），日志 `gate-cargo-test-k8536kvi.log`、`self-cargo-test-vm4d_ww3.log`；`cargo fmt --check`、`cargo clippy --locked --all-targets --all-features -- -D warnings` 通过。
- 文档：初始计划/进度 `49d0f29`；README 旧命令/旧文档标注仅旧版及 Go 现状 `d7cd408`；`docs/go-relay.md` 含可验证边界；旧文档 `docs/protocol.md`、`docs/self-host.md` 与旧配置/部署文件未改。
- 测试环境隔离：集成测试（`TestMain`）、relay 包测试（`TestMain`）与 `/tmp` 黑盒驱动均清除 HTTP(S)/ALL_PROXY 环境变量，避免回环 WebSocket 拨号受代理环境干扰（提交 `99c0a7d`）。
- 全量自检（工作树根，均经 `/tmp/p04-lead.oBJofknR/run`，硬超时 180 秒）：
  - `go test -mod=readonly -count=1 -timeout=170s ./...`：exit 0（7 个包全绿；`self-go-test-3zuif5l2.log`）
  - `go vet ./...`：exit 0；`go mod verify`：`all modules verified`；`gofmt -l ./cmd ./internal ./integration`：空输出；`git diff --check`：exit 0（`self-go-vet-bbzz4g_l.log`、`self-go-verify-es80x4h_.log`、`self-gofmt-yo6w4dmi.log`、`self-diff-check-jvxnpb66.log`）
  - `cargo fmt --check`：exit 0（`self-cargo-fmt-oeg0rmts.log`）；`cargo clippy --locked --all-targets --all-features -- -D warnings`：exit 0（`self-cargo-clippy-5bre6hzi.log`）
- 结构判据（工具来源 `github.com/unclebob/{crapper,dryer,mutator}`，并排位于 `.pipeline/tools/`，提交号 crapper `fdd0c01387e4211c74b23c2cdd11c06d90883838`、dryer `ad371d460854b937039410d2c3889a4da94a753a`、mutator `264dc965fa79b60942018143e7e323b517635a69`；依赖 tree-sitter-language-pack 1.29.0 pin `<2`、tree-sitter 0.27.0，解析器缓存按 manifest sha256 校验）：
  - 初测基线（HEAD `747acea`）：crapper 最差 15.3（`c2-crap2-emejdg4v.log`）、dryer 重复 0.84（`c2-dry2-ryclk95h.log`）、mutator 三文件分别为 76.3%/87.3%/61.1%（`c2-mut-*.log`）。
  - 最终复测：crapper `--threshold 10 internal cmd` exit 0（`final-crap-oo6jqq1t.log`）；dryer `--threshold 0.8 internal cmd` exit 0 无重复（`final-dry-3xnfvuik.log`）；mutator 全部 0 存活/0 未覆盖：config 127/127、identity 45/45、metrics 12/12、acl 1/1、tracer 2/2、service 8/8、cmd 26/26 均 100%（`final-mut-*.log`；manage 与 resources 为 0 sites）。
- 独立黑盒驱动（放 `/tmp/p04-relay-blackbox`，可复用）：
  - 构建：`go build -mod=readonly -o /tmp/p04-relay-blackbox/cardmind-relay ./cmd/cardmind-relay`
  - 运行：`(cd /tmp/p04-relay-blackbox && go run -mod=readonly . /tmp/p04-relay-blackbox/cardmind-relay)`
  - 结果：所有验收项 PASS、退出 0（`self-blackbox-run-kei4086u.log`）；自起独立进程、等待就绪、检查端口释放与日志/目录无敏感标记，全程约 4 秒。

## 4. 边界与后续核验

- 已验证：本机回环真实独立进程与真实仅 WebSocket、Noise 安全层 host；预留公告只含公网形态占位域 `/dns/relay.p04.example/tcp/443/tls/ws/p2p/<relay>`，voucher 签名与字段/限额正确；白名单边界、仅 `/p2p-circuit` 受限连接、双向合成数据逐字节一致、指标差仅预留/转发类；超额预留、并发、流量、时长与连接上限均有界并可恢复；无内容/票据/私钥日志或落盘；旧 Rust 43 项全绿。
- 未声称/未覆盖：不抓取中继线字节、不读中继进程内存、不做内核/磁盘取证；不覆盖真实双异网、公网 DNS/TLS 终止、反向代理、长期运行与部署后验证；外部未部署、未验证，留给后续 p04-probe、p04-release 与外部核验。
- 约束遵守：仅本工作树修改与提交；未改 CardMind、许可服务、旧 Rust/旧文档内容、主机配置；未连接生产或外部测试；未 push。
