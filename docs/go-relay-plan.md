# Go 受限中继计划（p04）

## 1. 目标与边界

在项目根目录用 Go 实现正式的 libp2p Circuit Relay v2 受限中继服务，命令行入口为 `cardmind-relay`，只服务本次显式允许的测试 PeerID。保留旧 Rust iroh 实现、全部授权与配置不变；新服务不迁移、不复用旧身份。

- 仅本机回环测试与合成数据；不连接生产、许可服务或外部网络。
- 只使用虚构占位域名（如 `relay.p04.example`）与合成 PeerID/身份。
- 旧文档与旧命令保留原文，只标明仅适用于旧版 Rust 实现；`README.md` 可调整以区分新旧入口。
- 本轮不修改 CardMind、不部署、不 push、不改主机配置。
- 验收标准 1–6 为本轮新行为；验收标准 7 为预走时已成立（回归）。

## 2. 三轮计划与外部边界

| 轮次 | 内容 | 状态 |
|---|---|---|
| p04-relay | 受限 Go 中继服务实现、自动化验收测试、结构判据与文档（复核三轮：公告保留用途域拒绝与配置错误信息不回显字段名） | 进行中 |
| p04-probe | 分机验收工具与反向代理实测 | 未开始 |
| p04-release | 打包、部署模板与运维说明 | 未开始 |
| 外部核验 | 真实双异网、公网部署与外部中继实测 | 未开始 |

外部未部署、未验证：本机只有回环测试，不能替代真实双异网与公网环境验证。

## 3. 本轮实现自验与后续核验的区分

- **本轮实现自验**（`p04-relay`）：在本机回环上从公开命令行入口驱动全部行为；运行 `go test`、`go vet`、`go mod verify`、`gofmt`、旧 Rust 全量测试及格式/静态检查；执行 crapper、dryer、mutator 结构判据；核对无内容或敏感数据落盘与日志、指标边界可观察。
- **后续核验**（不属于本轮）：`p04-probe` 的分机验收工具与反代实测；`p04-release` 的打包与部署模板；真实双异网连接、公网 DNS/TLS 终止、部署后的资源与断线恢复验证。以上均未做，不在本轮声称通过。

## 4. 公开接口与配置设计

- `cardmind-relay init -key <绝对路径>`：生成 Ed25519 身份，仅打印公开 PeerID；身份文件权限 0600，所在目录为私有目录；已存在时不覆盖。
- `cardmind-relay serve -config <绝对路径>`：读取严格配置（拒绝缺失、歧义、未知字段、非法值、旧授权 enforced 配置），失败关闭且不输出私钥等敏感内容；错误信息不回显未知/重复字段名或字段值。
- 配置约束：
  - 监听仅允许回环 WebSocket 多址（`/ip4/127.0.0.1/tcp/<port>/ws` 或 `/ip6/::1/...`）。
  - 公告仅允许公网形态 DNS + `/tcp/443/tls/ws` 多址，不含回环地址或私网域名；域名仅做语法与保留用途域校验、不做外部解析，拒绝 IP 字面量（包括 `/dns`/`/dns4`/`/dns6` 冒用 IP）、数字末标签/数字主机及简写、尾点、空/非法标签以及 `.localhost`/`.local`/`.test`/`.invalid`/`.arpa`（含 `.home.arpa`）/`.internal`/`.onion`/`.alt` 等保留用途域，保留 `.example` 测试占位；语法通过不代表域名已注册、可解析或公网可达。
  - 必须显式配置非空且合法的允许 PeerID 列表；旧 `[auth]`/enforced 配置字段一律拒绝。
  - 身份文件必须是绝对路径、普通文件、非符号链接、权限 0600、内容规范且合法的 Ed25519 私钥；种子与内嵌公钥必须一致，非规范编码与任何位篡改均失败关闭且进程正常非零退出。
  - 管理监听地址仅允许回环 TCP；配置显式资源上限。
- 管理端点：仅 `GET /healthz` 与 `GET /metrics` 可用（200）；其他方法（含 `HEAD`、`POST` 等）返回 405 且仅声明 `Allow: GET`；其他路径 404。`GET /metrics` 暴露预留、转发连接与字节等可区分指标，其中转发字节保留 `cardmind_relay_forwarded_bytes_total` 合计，并分别暴露 `cardmind_relay_forwarded_bytes_source_to_destination_total` 与 `cardmind_relay_forwarded_bytes_destination_to_source_total`，两方向之和与合计一致。管理监听严格回环，WS 端口不可读取管理端点。
- 信号：`SIGTERM` 后 10 秒内退出并释放端口；重启读取同一身份保持 PeerID。

## 5. 中继行为与资源限制

- 复用上游 `go-libp2p v0.53.0` 的 `circuitv2/relay` 与 Go 上游依赖缓存；不关闭校验、不使用 `replace`。
- host 仅启用 WebSocket 传输用于监听，不启用其他传输、发现、自动中继或 NAT 穿透；显式安装拒绝一切主动外拨的 ConnectionGater（拒绝 `InterceptPeerDial`、`InterceptAddrDial` 与出站 `InterceptSecured`，仅允许入站连接），阻断默认 AutoNAT 客户端及其他子系统的一切主动外拨。
- 通过 `AddrsFactory` 只公告配置的公网 DNS + 443/tls/ws 地址；预留响应包含正确 PeerID、签名 voucher 与公告地址，不泄露回环地址。
- 通过自定义 ACL 实现许可边界：仅允许白名单 PeerID 预留与拨号，禁止任意代理或绕路；不基于来源 IP 鉴权。
- 上限显式覆盖：预留数量（总量/每 Peer/每 IP）、转发并发（每 Peer/总量）、每电路中继字节数与时长、连接/流与内存资源上限；默认值面向低内存设备。
- 超额请求必须被有界拒绝或断开，并在释放后可正常恢复。
- 反向代理共享 IP 说明：默认 `max_reservations_per_ip` 为 8；反代后所有客户端共享代理 IP（回环），默认仅能保留 8 个预留。p04-probe 反代实测与后续部署须显式评估并按需调高该上限，不得误认为按真实客户端 IP 计数。

## 6. 测试与门禁

- 测试目录：`internal/`（单元与集成测试）、`integration/relay/`（真实进程/真实 host 黑盒验收）。
- 从公开入口驱动：构建二进制，单独启动 `serve` 进程，测试自行启动、等待就绪、结束进程并记录；每条用例不超过 180 秒。
- 全量测试（工作树根，每条经 `/tmp/p04-lead.oBJofknR/run` 前缀，硬超时 180 秒）：
  - `cargo test --locked --all-features`（旧 Rust 回归，43 项）
  - `go test -mod=readonly -count=1 -timeout=170s ./...`
  - `go vet ./...`
  - `go mod verify`
  - `gofmt -l` 需为空
  - `cargo fmt --check`
  - `cargo clippy --locked --all-targets --all-features -- -D warnings`
  - `git diff --check`
- 测试驱动：验收标准 1–6 每条先提交失败测试（失败原因必须是目标行为缺失），再提交最小实现并转绿，重构后复测；每条标准独立提交。验收标准 7 按回归处理，不要求先红。追加轮针对真实行为缺口先提交真实入口失败测试（分方向转发字节指标：真实双 host 分方向分阶段传输不同长度合成数据；中继 host 主动外拨门禁：连接入口测试与服务 host 拨号失败），亲跑红灯后再最小实现与重构；不把文档失败算作功能红灯。复核轮在本地原分支重排历史，将真实转发红测置于继电器 HOP 服务实现之前（因真实 host 缺少上游 HOP 能力而失败），再以中继实现同时转绿第 4、5 项；DNS 公告 IP/数字主机校验同样先真实 serve 入口红测再实现；旧尖端与旧证据保留记录。复核二轮要求身份种子篡改与非规范内容先真实 CLI 红测再实现并验证坏身份正常非零退出，管理端点 HEAD 先真实 HTTP 红测再改为 405。复核三轮要求公告保留用途域（含 `.onion`/`.alt`）先真实 serve CLI 红测再实现且拒绝为主动非零非超时；未知/重复配置字段名回显导致泄露先真实 CLI 红测再收敛为固定错误信息。
- 结构判据：`.pipeline/tools/` 下并排安装 `crapper`、`dryer`、`mutator`，工具来源确认后安装并将提交号记入进度；每轮重构前后量 crapper/dryer（CRAP < 10、结构重复相似度 < 0.8 且不高于基线），收尾与基线各量一次 mutator（零存活体且前后一致）；基线与重构后数值记入 `.pipeline/progress.md`。不降级、不跳过。
- 文档：`docs/go-relay.md` 为现状类；`docs/go-relay-plan.md` 与 `docs/go-relay-progress.md` 为本轮计划与进度台账过程稿，完成后保留。状态词仅用未开始/进行中/已完成。
