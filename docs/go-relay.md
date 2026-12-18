# Go 受限中继现状（p04-relay）

本文是现状类文档，描述当前仓库里的 Go 受限中继（`cmd/cardmind-relay`）。旧 Rust iroh 实现及其文档、配置、命令保持原样保留；旧文档里的 `cardmind-relay --config ...`、`config/relay.example.toml` 等命令与配置**仅适用于旧版 Rust 实现**，不是本文 Go 入口。Go 服务不迁移、不复用旧身份。当前仅完成本机回环实现与自验；尚未部署，真实双异网与公网环境未验证（属后续 p04-probe、p04-release 与外部核验）。

## 公开入口

```bash
go build -o /tmp/cardmind-relay ./cmd/cardmind-relay
/tmp/cardmind-relay init -key /abs/private/identity.key
/tmp/cardmind-relay serve -config /abs/relay.json
```

- `init -key <绝对路径>`：在私有目录（无组/其他权限、非符号链接）创建 0600 的 Ed25519 身份文件，仅向标准输出打印公开 PeerID；已存在时不覆盖。
- `serve -config <绝对路径>`：严格读取 JSON 配置；身份文件缺失、权限不是 0600、符号链接、内容非法或非 Ed25519、非规范编码（如冗余公钥回显或 protobuf 字段重排）或种子与内嵌公钥不一致（任意单比特篡改）时拒绝启动，进程以非零退出码正常退出而非继续运行，错误不输出私钥。启动成功后向标准输出打印 `peer_id=<公开 PeerID>`，收到 `SIGTERM`/`SIGINT` 后关闭服务并释放端口。

## 严格配置

配置文件必须是绝对、规范路径的 JSON 对象，拒绝重复键、未知字段、非法类型、尾随数据与旧授权 enforced 配置（例如 `[auth]`、`auth_service_url`、`session_signing_key` 等旧字段或旧 TOML）。任何校验失败都失败关闭，进程主动非零退出；错误信息不回显未知/重复字段名、字段值或私钥等敏感内容（缺失字段与类型错误只提示固定的 schema 字段名）。

| 字段 | 说明 |
|---|---|
| `listen` | 必填，仅允许回环 WebSocket 多址，如 `/ip4/127.0.0.1/tcp/<port>/ws` 或 `/ip6/::1/tcp/<port>/ws` |
| `announce` | 必填，仅允许公网形态 DNS + `/tcp/443/tls/ws`，如 `/dns/relay.p04.example/tcp/443/tls/ws`；接受 `dns`/`dns4`/`dns6`。仅做语法与保留用途域校验、不做外部 DNS 解析，语法通过不代表域名已注册、可解析或公网可达。拒绝 IP 字面量（包括 `/dns`/`/dns4`/`/dns6` 冒用 IP，如 `127.0.0.1`、`192.168.1.10`、`8.8.8.8`）、数字末标签/数字主机与简写（如 `127.1`、`relay.123`、`relay.9`）、尾点、单标签、空/非法标签以及保留用途域 `.localhost`/`.local`/`.test`/`.invalid`/`.arpa`（含 `.home.arpa`）/`.internal`/`.onion`（RFC 7686）/`.alt`（RFC 9476）（大小写与尾点变体同样拒绝）；保留 `.example` 作为测试占位 |
| `key_file` | 必填，身份文件绝对规范路径 |
| `management_listen` | 必填，仅允许回环 IP 的 `host:port`（端口 1–65535） |
| `allowed_peers` | 必填，非空、无重复、合法的 libp2p PeerID 列表 |
| `limits` | 可选对象，缺省使用低内存默认值；未知字段、非整数、越界或零值拒绝 |

`limits` 字段（均显式配置，缺省值为低内存默认值）：`reservation_ttl_seconds`（600）、`max_reservations`（16）、`max_reservations_per_peer`（1）、`max_reservations_per_ip`（8）、`max_circuits_per_peer`（2）、`circuit_duration_seconds`（300）、`circuit_bytes`（1048576，1 MiB）、`buffer_size`（2048）、`max_streams`（64）、`max_connections`（32）、`max_memory_bytes`（33554432，32 MiB）。注意：默认 `max_reservations_per_ip` 仅 8；反向代理后所有客户端共享代理 IP（回环），默认仅能保留 8 个预留，反代部署与 `p04-probe` 实测须显式评估并按需调高该上限，不能按真实客户端 IP 假设计数。

## 管理端点

管理 HTTP 监听只绑定配置的回环地址，仅提供两个 GET 端点（`/healthz` 与 `/metrics`）；其他方法（包括 `HEAD`、`POST`、`PUT`、`DELETE`、`OPTIONS`、`PATCH`）返回 405 且仅声明 `Allow: GET`，其余路径返回 404；WebSocket 监听端口不能读取管理端点。

- `GET /healthz`：200，JSON `{"status":"ok","peer_id":"<公开 PeerID>"}`。
- `GET /metrics`：200，纯文本指标，区分预留、转发连接与字节，并暴露当前资源上限：`cardmind_relay_active`、`cardmind_relay_reservations_total`、`cardmind_relay_reservations_rejected_total`、`cardmind_relay_reservations_active`、`cardmind_relay_forwarded_connections_total`、`cardmind_relay_forwarded_connections_rejected_total`、`cardmind_relay_forwarded_circuits_active`、`cardmind_relay_forwarded_bytes_total`（合计）、`cardmind_relay_forwarded_bytes_source_to_destination_total` 与 `cardmind_relay_forwarded_bytes_destination_to_source_total`（两方向分别计数，之和与合计一致）以及 `cardmind_relay_limit_*` 上限值。

## 中继行为与许可边界

- 服务 host 只监听配置的回环 WebSocket 地址，安全层只启用 Noise；不启用其他传输、发现、自动中继或 NAT 穿透；显式安装拒绝一切主动外拨的 ConnectionGater（拒绝 `InterceptPeerDial`、`InterceptAddrDial` 与出站 `InterceptSecured`，入站连接放行），阻断默认 AutoNAT 客户端等一切主动外拨，只接受入站连接并在既有连接上转发。
- 预留公告仅来自配置的 `announce` 地址（由 `AddrsFactory` 与预留地址过滤共同约束），回包中只包含 `<announce>/p2p/<relay PeerID>`，不泄露回环或 IP 地址。
- 预留 voucher 由中继身份签名，包含 Relay PeerID、预留 PeerID 与到期时间；回包限额与配置的 `circuit_duration_seconds`、`circuit_bytes` 一致。
- 许可按 `allowed_peers` 显式 PeerID 白名单判定，不基于来源 IP 或代理 IP；非白名单 Peer 的预留、非白名单源/目标拨号、未预留目标与非法目标均被拒绝，不允许任意代理或绕路。
- `internal/relay` 将上游 `go-libp2p v0.53.0` 的 `circuitv2/relay` 事件映射到本地指标。
- 资源上限显式落地：`limits` 的预留/电路/流量/时长进入 `circuitv2/relay` 资源与每电路限额；`max_streams`、`max_connections`、`max_memory_bytes` 通过固定 libp2p ResourceManager 限制系统、瞬态、服务、中继服务与每 Peer 的流、连接与内存。缺省值面向低内存并在 `/metrics` 的 `cardmind_relay_limit_*` 暴露。超额预留/连接请求被拒绝，超出 `circuit_bytes` 的每方向流量被截断，达到 `circuit_duration_seconds` 的电路被断开；释放或重连后资源可恢复。
- 服务不配置发现、bootstrap 或任何公网拨号；仅回环监听，中继转发连接目标须为白名单内且已预留的 Peer（上游仅使用既有连接），不存在任意公网拨号或绕路代理。

## 可验证边界（criterion 5）

本轮自动化在本机回环使用真实独立进程与真实仅 WebSocket、Noise 安全层的 libp2p host 验证以下行为，并明确其边界：

- **已验证**：两个白名单 host 不监听任何直连地址，仅经服务的 `/p2p-circuit` 受限连接（双方 `Stat().Limited=true`、`RemoteMultiaddr` 含 `/p2p-circuit`、出站 `Transport=p2p-circuit`；入站接收端 `ConnState().Security=/noise`），在两个方向逐字节交换随机合成数据并比对一致；连接前后对比 `/metrics`，只有预留与实际转发类指标发生变化（预留总数/活跃数、转发连接总数/活跃电路、转发字节），其余指标（含拒绝计数、上限、服务活跃状态）保持不变；预留凭证（voucher）、合成载荷、身份私钥原文及其常见编码不出现在服务日志、服务工作目录、服务 `TMPDIR` 或测试临时配置/密钥目录的新文件中；服务不落盘内容或票据，也不写数据库。
- **方向性转发字节与主动外拨门禁已验证**：保留 `cardmind_relay_forwarded_bytes_total` 合计，同时由服务端对 hop/stop 流按复制阶段分别计数 `cardmind_relay_forwarded_bytes_source_to_destination_total`（源→目的）与 `cardmind_relay_forwarded_bytes_destination_to_source_total`（目的→源）；两个真实 host 分阶段传输不同长度随机合成数据，两方向指标分别增量、合计等于两方向之和、数据阶段预留与其他非字节指标不变、日志/工作目录/指标中无 payload 原文及编码。服务 host 显式安装 ConnectionGater，拒绝一切主动外拨（`InterceptPeerDial`、`InterceptAddrDial` 与出站 `InterceptSecured`），测试确认中继 host 对监听目标拨号失败且目标未收到入站连接。
- **资源上限已验证**：缺省与自定义 `limits` 在 `/metrics` 可见；超额预留（总量与每 IP）、超过 `max_circuits_per_peer` 的并发/连接被拒绝，关闭电路后恢复；超过 `circuit_bytes` 的大流量请求被每方向限额截断（实测转发字节增量被限制在 2 倍限额内），达到 `circuit_duration_seconds` 的电路被断开，之后重新预留/连接可恢复；`max_connections` 通过固定 libp2p ResourceManager 实际限制连接数，流与内存上限同样由该固定 limiter 显式设置，服务不进行任意公网拨号。
- **未声称/未覆盖**：测试不抓取中继套接字线字节、不读取中继进程内存、不做内核/磁盘取证，因此“中继不持有明文内容”的结论来自端到端 Noise 加密与受限转发行为，而不是对中继内存的观测；`Noise` 端到端加密使中继只转发密文流。测试仅在回环与合成数据上进行，不代表真实双异网、公网 DNS/TLS 终止、反向代理、长期运行或部署后行为；这些属后续 p04-probe、p04-release 与外部核验，当前外部未部署、未验证。旧 Rust iroh 实现、授权、session 与旧版命令保留可用；旧文档内容不改，仅在此说明其仅指旧版。

## 打包与部署交接（p04-release）

- 受限离线发布包由仓库根 `scripts/package-release.sh` 生成（默认占位域名 `relay.example.com`，可选 `--domain <fqdn>` 按严格公网 DNS 语法渲染 announce）；包内模板位于 `deploy/go/`，完整校验、安装、nginx 增量、探针验收与回滚步骤见 `docs/go-relay-deploy.md`。
- 当前仍是未部署状态：真实 nginx/`nginx -t`、systemd 安装启动、Linux 二进制实际运行、真实双异网与生产部署未验证；外部核验未开始。打包脚本、systemd 与 nginx 模板只做静态核对与本机回环同源原生服务实测，不把这些本机结果当作真实部署或双异网验证。
