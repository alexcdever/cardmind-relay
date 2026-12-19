> **历史文档，仅记录已结束的 Rust/iroh 阶段，不再适用。** 当前 Go 契约见
> [`docs/protocol.md`](../protocol.md)，项目入口见 [`README.md`](../../README.md)。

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
| p04-relay | 受限 Go 中继服务实现、自动化验收测试、结构判据与文档（复核三轮：公告保留用途域拒绝与配置错误信息不回显字段名） | 已完成 |
| p04-probe | 分机验收工具与反向代理实测（P0-4 本地支撑；外部跨网核验仍不在本轮；含返修轮与返修轮二） | 已完成 |
| p04-release | 打包、部署模板与运维说明 | 已完成 |
| 外部核验 | 真实双异网、公网部署与外部中继实测 | 未开始 |

外部未部署、未验证：本机只有回环测试，不能替代真实双异网与公网环境验证。`p04-probe` 是本机等效场景的验收工具与反代实测，不关闭 CardMind P0-4 的外部跨网项；P0-4 外部项仍未开始。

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


## 7. p04-probe 计划（分机验收工具与 WSS 反代实测）

### 7.1 目标、范围与 P0-4 绑定

状态：已完成（复开返修二：交换流实际连接校验与公开 DNS 测试隔离；仅本机回环与本地等效反代验收；CardMind P0-4 第 6 项外部跨网核验仍未开始，不由本轮关闭）。

本轮对应 CardMind `docs/go-rewrite-plan.md` 的 `P0-4`（libp2p 两真实进程、强制 Circuit Relay v2、失败回退与断线恢复）的本地支撑：在仓库根用 Go 构建 `cmd/relay-probe`，以显式 WSS multiaddr 连接指定中继，在两个独立进程之间执行一次无直连、无发现、无代理绕行的受限中继双向合成数据验证，并验证标准 WSS 反代等效场景（本机 TLS 终止 + 精确根路径 `/` Upgrade 代理）。本轮只提供本机回环等效证据，**不关闭** P0-4 第 6 项外部跨网验证；CardMind 文档与代码不修改。

- 仅改 scope：`cmd/relay-probe/`、`internal/probe/`、`integration/probe/`、`docs/go-relay-probe.md`、`docs/go-relay-plan.md`、`docs/go-relay-progress.md`、`README.md`、`.gitignore`、`go.mod`、`go.sum`。
- 身份复用 `internal/identity` 的 Ed25519 规范（0600 文件、0700 私有目录、不覆盖、不打印私钥、严格加载）；测试密钥只在临时目录，不进 Git。
- 所有域名仅为虚构占位（如 `relay.example.com`）；只用回环与合成数据；不连生产/外测/主机配置；不 push、不部署。
- 旧 Rust 实现与旧文档内容不改；Go 服务与旧 Rust 全量测试保持通过。

### 7.2 公开 CLI 与行为契约

- `relay-probe keygen -key <绝对路径>`：只向 stdout 输出一行公开 PeerID；私钥只在本机私有目录（0700）以 0600 创建，不覆盖已有文件，不打印私钥；拒绝不安全目录/路径/多余参数；生成的身份可被服务与探针同样重启加载同 PeerID。
- `listen` 与 `dial` 都接受 `-key <私钥文件> -relay <完整 WSS multiaddr 含 /p2p/<relayPeerID>> -peer <预期对端 PeerID> -timeout <时长> [-ca <临时 PEM CA>]`；`dial` 另有 `-bytes <载荷字节数>`（默认 4096，范围 64–131072，双向总流量低于服务默认单方向 1 MiB 限额）。
- `-relay` 只接受 TLS+WS 形态：公网 `/dns/<占位域名>/tcp/443/tls/ws/p2p/<R>`，或本机反代 `/ip4/127.0.0.1/tcp/<临时端口>/tls/sni/<占位域名>/ws/p2p/<R>`；拒绝明文 WS、缺 TLS、HTTP 路径组件、缺失或多余 relay PeerID、错误端口/身份、非公网保留用途域。`-timeout` 范围 1s–300s，非法参数与缺失参数退出码 2；运行/验证失败非零；不提供跳过 TLS 校验的开关。不传 `-ca` 使用系统根证书，`-ca` 仅本机测试用。
- 退出码：参数/用法错误 2；身份、配置、TLS、voucher、连接、回显/确认、超时等运行失败 1；成功 0。
- 输出：stdout 每行一个可机读 JSON 对象（`listen` 先输出 ready 事件行，再等待；成功后输出结果行；`dial` 成功输出结果行），包含 `role`、`peer`、`remote_peer`、`relay`、`relay_addr`（不含敏感内容）、`path`、`limited`、`transport`、`security`、`connstate_transport`、`connstate_security`、`listen_addrs`、`sent_bytes`、`received_bytes`、`echoed_bytes`、`verified` 等字段；`transport`/`security` 为逻辑路径与 host Noise-only 协商配置（入站安全状态验证；出站仅校验 host Noise-only 配置与入站验证），`connstate_*` 为从承载交换协议的实际流 `stream.Conn().ConnState()` 原样复制的权威原始实测（listen `tcp`/`/noise`，dial `p2p-circuit`/空；拨号端实际流连接与先前 `ConnsToPeer` 候选不一致时失败）；不含载荷内容、私钥或 voucher 原文。stderr 仅输出简短状态/错误，不输出敏感内容。

### 7.3 验收标准（p04-probe）

1. `keygen` 生成身份：只输出一行公开 PeerID；文件 0600、私有目录 0700；不覆盖已有文件；不打印私钥；拒绝不安全目录/路径/多余参数；服务与探针可重启加载同 PeerID。
2. `listen`/`dial` 参数与 TLS 契约：完整 WSS multiaddr 校验、`-bytes` 范围与默认值、`-timeout` 范围、`-key`/`-ca` 规则；拒绝明文 WS/缺 TLS/HTTP 路径/缺多余 PeerID/错误端口或身份；拒绝无 `-ca` 的不受信任证书、错误 CA、错误 SNI/证书、错误 peer；参数错误退出码 2，运行失败非零，不泄私钥/内容/票据。
3. 本机 WSS 反代等效与 `listen` 预留：真实独立 `serve` 进程（回环随机端口、公告 `/dns/relay.example.com/tcp/443/tls/ws`、白名单含 A、B）经本机独立 TLS 终止与精确 `/` Upgrade 代理（只放行 exact `/` 且带 Host/Upgrade/Connection 的 WebSocket Upgrade，非 WS GET `/`、`/relay`、`/metrics` 等不进入新后端，代理到后端仍为 `/`，验证 101 与 SNI）；`listen` 经显式 WSS 反代地址预留并校验 voucher 由配置 relay PeerID 签名、Relay=中继、Peer=A、到期有效且限额非零，公告地址仅公网 DNS+443+TLS+WS 且与中继域名一致、不含回环/IP/私网；输出 ready 行后等待，在 timeout 内可被拨号；无人拨号则超时非零。
4. `dial` 仅经 `/p2p-circuit` 真实受限双向交换：两端独立进程通过同一 WSS 地址与 `-peer`；host 仅 WebSocket+Noise、无监听直连地址、无 mDNS/bootstrap/发现/自动转发；连接门禁只允许指定中继与到预期对端的电路拨号、拒绝入站非预期 peer；清空/绕开 HTTP(S)/ALL_PROXY；使用 `WithAllowLimitedConn` 与 `WithNoDial` 避免直连绕路；两端验证对方 PeerID、受限标志、中继路径、实际 transport 与 `/noise`；双向发送不同长度随机合成负载、逐字节比较并由 A 回显加确认；A 仅在 B 确认校验成功后退出 0、B 完整校验后退出 0，失败/截断/超时非零；stdout 为可机读 JSON；服务指标拨号前转发为 0、拨号后预留与转发连接及双向字节增加；服务日志/工作目录/临时目录无合成负载、私钥、票据落盘或打印；进程回收。
5. 拒绝与失败路径真实从入口：中继未启动/断开、未预留或错误目标 PeerID、非白名单第三身份或未授权拨号、证书错误、不完整/分歧回显或确认超时均非零退出且不偷偷直连；参数/冲突/缺配置失败不启动连接；旧 Rust 实现、授权/session 与旧版行为保留；Go 与 Rust 全量测试通过。

### 7.4 本地验收与未做外部核验的区分

- **本轮本地验收**：本机回环真实独立进程；自建临时目录、回环随机端口、TLS 测试 CA 与自签/测试叶证书；自建独立 TLS 终止 + 精确 `/` Upgrade HTTP/1.1 反代；占位域名 `relay.example.com`；真实 libp2p WebSocket+Noise host 经 `/p2p-circuit`；合成随机数据；`/metrics` 差分；结构判据与全量门禁；独立黑盒与 `lead-wss.py` 本地驱动。
- **未做外部核验（明确不声称）**：真实 nginx 或生产反代配置；真实双异网/跨 NAT/公网 DNS 与系统 CA 签发证书；真实公网 WSS 443 服务部署与可达性；长期运行、断网重连恢复与生产观测。CardMind P0-4 第 6 项仍保持未开始/阻塞，不由本轮的本地等效结果替代。

### 7.5 测试驱动与结构判据

- 每条验收标准 1–5 先提交真实入口失败测试并实跑红（失败原因必须是目标行为缺失，不以缺文档冒充），再最小实现转绿、补测/重构，分别提交。
- 结构判据工具与 p04-relay 相同：`.pipeline/tools/` 并排 crapper `fdd0c01387e4211c74b23c2cdd11c06d90883838`、dryer `ad371d460854b937039410d2c3889a4da94a753a`、mutator `264dc965fa79b60942018143e7e323b517635a69`；Python 3.15 `.venv` 实体目录、`tree-sitter-language-pack<2`（1.29.0）；工具源码/.venv/.metrics 不进提交，`.metrics` 结束清理。crapper CRAP < 10、dryer 相似度 < 0.8 无候选、mutator 0 存活 0 未覆盖；基线与改后数值记入 `.pipeline/progress.md` 与进度台账。
- 全量门禁每条 180 秒硬超时；Go test/vet/mod verify/gofmt；Rust 43 项 + fmt + clippy；独立黑盒自检；最终 `git status` 干净。

### 7.6 返修轮记录（已完成）

状态：已完成。`task.md` 任务描述不变，验收标准不放宽；仅修复独立审查发现的两处输出与测试覆盖问题，并补齐原始事实字段与断线通道的测试。

1. **原始 `ConnState` 字段**：`Outcome`/`ResultEvent` 增加从 `Conn.ConnState()` 原样复制的 `connstate_transport` 与 `connstate_security`，保留现有 `transport:"p2p-circuit"`、`security:"/noise"` 字段名称与含义。文档明确 `transport` 是经 multiaddr 与 `ConnState` 验证的逻辑电路路径，`security` 是 host 仅 Noise 配置并由入站安全状态验证的协商配置；原始字段是权威实测，不能把出站逻辑 `security` 冒称 outbound 原始 `ConnState.Security`。先增加序列化与真实两端字段测试并单独提交红测试（旧输出因缺字段真实失败），再最小实现与重构分别单独提交；实际两端应分别报告原始字段 `tcp`/`/noise`（listen）与 `p2p-circuit`/空（dial）。
2. **断线监听通道关闭语义**：`WatchRelayDisconnect` 的通知通道改为无缓冲并在收到匹配断线事件时 `close(lost)`，取消、非 relay 事件与订阅关闭不假报断线，订阅关闭不泄漏。先提交真实失败测试（收到事件后读取返回 `ok=false`、无消费者时也能退出且不阻塞、取消/非 relay 事件不关闭），再实现绿与重构分别单独提交；重新运行 `watch.go` 变异测试要求 0 存活 0 未覆盖。
3. **验证与记录**：本轮开始前作用域 `cmd/relay-probe internal/probe` 的 crapper/dryer/mutator 完整基线已记录（crapper 最差 8.1、dryer 无重复、mutator 442 sites 中 441 杀死 1 存活 0 未覆盖），每条改动后重测；最终严格 CRAP < 10、dryer `--threshold 0.8` 无重复、mutator `--no-coverage --mutate-all` 442/442 杀死、0 存活 0 未覆盖（所有目标 Go 文件逐文件运行）。全量 Go/Rust 门禁、格式/静态检查、独立黑盒与本机 WSS 反代驱动自验均通过；完成进度在 `docs/go-relay-progress.md` 第 10 节与最后单独提交记录。

### 7.7 返修轮二记录（已完成）

状态：已完成。`task.md` 任务描述不变，验收标准不放宽；只修复独立复验发现的两项阻断，不改已有字段语义、不弱化测试。两项修复均先红后绿、补测、重构、文档分开提交；最终全量门禁、sandbox 限回环全量测试、严格结构判据（CRAP 最差 8.1042、dryer 无重复、mutator 448/448 全杀）、lead 脚本与黑盒自验通过，详见 `docs/go-relay-progress.md` 第 11 节。

1. **交换流实际连接校验与来源**：`DialSession` 在 `h.NewStream` 取得成功后，以实际新建交换流的 `stream.Conn()` 为准：对其做 `connInfoFrom(stream.Conn(), expected)` 与 `validateExchangeConn(info, false)` 校验，`Outcome` 的 `connstate_transport`/`connstate_security` 来自 `stream.Conn().ConnState()`；必须核验实际流连接是预期 peer、有限、中继路径，不再以先前 `ConnsToPeer(expected)` 的候选连接取值。保留对 `ConnsToPeer` 连接数与路径的基本检查（不可绕过），候选连接与实际流不一致时必须失败（如独立复验中候选 `Security=/noise` 而实际流为空的情形）。先加真实行为红测（fake host/stream 让候选连接与 `stream.Conn()` 状态不同；旧实现返回候选值而测试期待实际流或被拒，且红失败是行为错误而非编译失败），单独提交红；再最小实现绿、补测、重构分别单独提交；同步更新 `docs/go-relay-probe.md`，明确 `connstate_*` 来自实际交换 `stream.Conn()`，既有 `transport`/`security` 逻辑语义保持。
2. **公开 DNS 参数测试隔离外部网络**：`integration/probe/flags_test.go` 的 `valid public dns form is accepted by argument parsing` 不再进入 `h.Connect` 与 libp2p DNS resolver。改为不触发任何外部 DNS/网络的测试（例如保留有效公网 WSS 参数但用不存在的绝对路径 `-key` 让身份加载阶段快速失败，或纯参数校验入口）；先记录旧用例的解析风险或隔离证据，再改测试。扫描所有测试确认其余用例只访问回环；必要时用 macOS `sandbox-exec` 只允许本地回环出站后跑全量 Go 测试作为无外联证据（报命令与退出码，不声称实际抓包）。
3. **验证与记录**：先记录本轮改动前作用域结构基线；改后重跑原测试、全量 Go 10 包、`go vet`、`go mod verify`、`gofmt`、Rust 43 项 + fmt + clippy、`git diff --check`（每条 180 秒硬超时并留日志）；crapper 作用域严格 < 10（核查 `.metrics/crap.edn` 数值不只看退出码）、dryer `--threshold 0.8` 无重复、mutator `--no-coverage --mutate-all` 逐文件全目标 0 存活 0 未覆盖（新增/修改函数一起，如实记录 watch、session、others）；亲自跑 `/tmp/p04-lead.oBJofknR/lead-wss.py`、`lead-final-check.py` 与黑盒，确认两端真实原始字段仍为 listen `tcp`/`/noise`、dial `p2p-circuit`/`""`，无 payload/private/voucher 泄漏，进程全部回收；结束清理 `.metrics/`、工作树 `target`、临时产物与进程（保留 `.pipeline/tools` 与共享 main target）；更新 `.pipeline/progress.md`、`.pipeline/executor.md`（≤80 行）并单独提交完成进度，最后 `git status` 干净、scope 检查干净。

## 8. p04-release 计划（受限离线部署包、模板与运维交接）

状态：已完成（仅脚本/模板/本机回环同源实测与静态/文档验收；外部核验、真实 nginx/`nginx -t`、真实 systemd 安装/启动、Linux 二进制运行、真实双异网与生产部署仍为未开始/未验证）。本轮只交付可在 OpenClaw 主机上手工执行的受限离线发布包脚本、部署模板、自动化静态/本机实测与运维交接文档；**不是实际部署**。外部核验、真实 nginx/`nginx -t`、真实 systemd 安装/启动、Linux 二进制运行、真实双异网与生产部署均未开始/未验证，不由本轮关闭。

### 8.1 范围与边界

- 仅改任务描述 scope：`scripts/package-release.sh`、`deploy/go/`、`integration/release/`、`docs/go-relay-deploy.md`、`docs/go-relay-plan.md`、`docs/go-relay-progress.md`、`docs/go-relay.md`、`docs/go-relay-probe.md`、`README.md`。
- 只用占位域名 `relay.example.com`（脚本 `--domain` 可渲染合法公网 DNS 语法，但不在仓库/脚本写真实生产域名）、合成数据、临时目录与随机回环端口；不联网、不 DNS 解析、不 push/部署、不修改主机配置、旧 Rust/旧文档内容/CardMind/许可服务。
- 保留旧 Rust iroh 服务与旧端口 3340/9091 原样；新 Go 服务固定回环 WS 3341 与管理 9092，nginx 增量只代理 exact `/` 的 HTTP/1.1 WebSocket Upgrade 到 127.0.0.1:3341，管理端点不暴露。
- 无新增生产 Go 代码；本轮仅 Bash 打包脚本、部署模板/配置、测试（`integration/release/` 仅 `*_test.go`）与文档；沿用既有生产 Go 结构判据结果，不重复量未变生产 Go。

### 8.2 交付项与验收标准

1. 打包脚本与交付包（本轮新行为）：`bash scripts/package-release.sh [--domain <fqdn>]` 严格校验公网 DNS 语法（拒绝 IP/数字主机/保留域/大写/非法字符/选项与路径注入），先 `go mod verify` 与 `-mod=readonly` checksum 校验，再 `CGO_ENABLED=0 -trimpath` 构建 linux/amd64 `cardmind-relay` 与 `relay-probe`、darwin/arm64 `relay-probe`；成功在 `/tmp` 用 `mktemp -d` 创建唯一 0700 目录并仅向 stdout 输出绝对路径；失败非零、清理半成品、不覆盖已有目录；显式清单包含三个二进制、严格 JSON 示例配置（announce `/dns/<domain>/tcp/443/tls/ws`、非法 `allowed_peers` 占位符、生产 `key_file` 路径）、systemd 单元、nginx map/server 增量模板、三份文档、REVISION/BUILD_INFO 与覆盖全部载荷的 SHA256SUMS；目录 0700、文本 0600、二进制 0700；不含源码、私钥、真实配置、票据、用户路径、调试产物或旧服务。
2. 模板与配置实测（本轮新行为）：未填模板启动失败关闭；按文档替换临时私钥/合法 PeerID/随机回环端口后本机同源原生构建服务 `/healthz` 200 且 `peer_id` 稳定、`/metrics` 200、管理仅回环、`SIGTERM` 回收端口、重启同 PeerID；systemd 单元静态断言独立命名、专用非 root 用户/组、只读系统/PrivateTmp/UMask/NoNewPrivileges/空能力集/LimitCORE=0/LimitNOFILE/TasksMax/MemoryHigh/MemoryMax/GOMEMLIMIT/GOMAXPROCS/`ExecStart` 调 `serve -config`/SIGTERM/停服超时/失败重启与 1 核 957MiB 总、约 320MiB 余量预算；不本地安装或自称 systemd 已跑。
3. nginx 增量模板（本轮新行为）：http 作用域 map 与 server 内 include 分离；仅对 exact `/` 且标准 `Upgrade: websocket` 的 HTTP/1.1 请求保留原始 `/` 代理到 127.0.0.1:3341，带 Host/Upgrade/Connection upgrade 头、网关超时、不缓存、不记录敏感；非 WS 根请求与 `/relay` 等原路径及旧 3340/9091 保持；配置内任何路径不能到达 127.0.0.1:9092 或管理端点；文档提醒 error_page 418 与原有 error_page 的保留；引用已有本机等效反代测试，明确未在真实 nginx/生产主机运行 `nginx -t`。
4. 运维文档（本轮新行为）：`docs/go-relay-deploy.md` 与脚本/模板/CLI 逐项一致，含校验、版本化安装、非 root 用户/目录/私钥本地生成（只输出公开 PeerID，私钥不打印/不复制/不入包）、严格配置白名单与 `--domain` 渲染、systemd 启停与本地 health/metrics、nginx 备份/增量/`nginx -t`/reload、分机探针两机命令与预期 JSON/指标判读、旧协议与 enforced/auth/session 差异、后续 license 门控尚未实现边界、反代共享 IP `max_reservations_per_ip=8` 注意、回滚与白名单撤销重启、真实 nginx/双异网/部署未验证。
5. 回归（预走时已成立）：既有 Go 10 包测试、go vet、go mod verify、gofmt、旧 Rust 43 项及 cargo fmt/clippy 全部通过；旧 Rust 源码/旧配置/旧教程不改；测试只用回环与临时目录、硬超时 180 秒、无外网/DNS。

### 8.3 测试驱动与未做边界

- 验收标准 1–4 每条先提交真实入口失败测试并实跑红（失败原因是目标行为尚未实现，不以缺文档冒充功能红灯），再最小实现转绿、补测/重构分别提交；验收标准 5 按回归处理。
- 所有命令经 `/tmp/p04-lead.oBJofknR/run` 180 秒硬超时运行并留日志；全量 Go、Rust、格式/静态检查、`git diff --check`、`git status` 与 scope 检查收尾。
- **未做/未声称（保持未开始/未验证）**：真实 nginx 配置加载与 `nginx -t`、真实 systemd 安装/启动、Linux amd64 二进制运行（只做交叉构建静态 ELF 检查与本机同源原生服务实测）、真实双异网/跨 NAT/公网 DNS/TLS 443/系统 CA、长期运行与生产部署；外部核验仍未开始。验收标准 1–4 均以真实入口失败测试先红后绿并补测/重构，验收标准 5 回归门禁通过；完整提交链、命令与日志证据记录于 `docs/go-relay-progress.md` 第 12 节。
