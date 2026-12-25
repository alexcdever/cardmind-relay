# Go 受限中继现状

本文描述当前仓库中的 Go 版受限中继 `cmd/cardmind-relay`。它是仓库唯一的
产品实现：WebSocket 传输、libp2p Noise 安全层、Circuit Relay v2 与
`/p2p-circuit` 受限电路。旧实现只保留在 Git 历史与 `docs/history/`。

## 生产状态

- Go 服务已于 **2026-12-18** 部署，release **`1a2d7ae`**。
- 仓库文档与示例模板只写占位域名 `REPLACE_WITH_PUBLIC_DOMAIN`（打包默认渲染为
  `relay.example.com`）；README 与自托管指南的生产状态另行列真实入口。发布包
  在打包时按 `--domain` 把真实域名渲染进包内 `config/relay.example.json` 与
  `BUILD_INFO`，不把真实域名写进仓库内的配置模板或示例配置。
- 健康检查返回的公网 PeerID 为 **`12D3KooW…BXmt9`**，服务状态 **active**。
- 公网 TLS 由宿主机 nginx 终止，只转发精确 `/` 的 WebSocket Upgrade 到
  `127.0.0.1:3341`，并额外只把精确 `/session` 反代到 `127.0.0.1:9092`；
  管理口只监听 `127.0.0.1:9092`，`/healthz` 与 `/metrics` 不经 nginx 暴露。

## 公开入口

```bash
go build -mod=readonly -o /tmp/cardmind-relay ./cmd/cardmind-relay
/tmp/cardmind-relay init -key /abs/private/identity.key
/tmp/cardmind-relay serve -config /abs/relay.json
```

- `init -key <绝对路径>`：在私有目录创建 0600 的 Ed25519 身份文件，只向
  stdout 打印公开 PeerID；已存在时不覆盖。
- `serve -config <绝对路径>`：严格读取 JSON 配置；身份文件或配置非法时失败
  关闭并以非零退出码退出。启动成功后向 stdout 打印 `peer_id=<公开 PeerID>`，
  收到 `SIGTERM`/`SIGINT` 后关闭服务并释放端口。
- `go.mod` 声明的 Go 版本为 `1.26.0`。`init`/`serve` 成功退出 0；参数/用法
  错误退出 2；身份、配置或服务启动失败退出 1。
- 服务读取身份文件时要求它是大小不超过 4096 字节的普通 Ed25519 文件、权限
  恰好 0600，父目录是非符号链接的真实目录且不允许组/其他权限；不满足则失败
  关闭。

## 严格 JSON 配置

配置文件必须是绝对、规范路径的 JSON 对象，大小为 1–65536 字节；拒绝重复键、
未知字段、非法类型、尾随数据与非规范路径。任何校验失败都失败关闭，错误信息
不回显未知字段值、配置内容或私钥。

| 字段 | 说明 |
|---|---|
| `listen` | 必填，仅允许回环 WebSocket 多址，如 `/ip4/127.0.0.1/tcp/<port>/ws` 或 `/ip6/::1/tcp/<port>/ws` |
| `announce` | 必填，仅允许公网形态 DNS（`/dns`、`/dns4`、`/dns6`）+ `/tcp/443/tls/ws`，如 `/dns/relay.example.com/tcp/443/tls/ws`；只做语法与保留域校验，不解析 DNS |
| `key_file` | 必填，身份文件绝对规范路径 |
| `management_listen` | 必填，仅允许回环 IP 的 `host:port`（端口 1–65535） |
| `allowed_peers` | 必填，非空、无重复、合法的 libp2p PeerID 列表 |
| `limits` | 可选严格对象，缺省使用低内存默认值；未知字段、非整数、越界或零值拒绝 |

`announce` 拒绝 IP 字面量、全数字 TLD、尾点、单标签、空/非法
标签以及 `.localhost`/`.local`/`.test`/`.invalid`/`.arpa`（含 `.home.arpa`）/
`.internal`/`.onion`/`.alt` 等保留域；保留 `.example` 作为测试占位。语法通过
不代表域名已注册、可解析或公网可达。

`limits` 省略任一键时保留该键默认值，值须为有符号 64 位 JSON 整数并落在
允许范围内。内存、流和连接限制进入 libp2p 固定 ResourceManager；预留、电路
与流量限制由 Circuit Relay v2 资源配置执行。

| 配置键 | 默认值 | 允许范围 | 执行边界 / 指标 |
|---|---:|---:|---|
| `reservation_ttl_seconds` | 600 | 1–604800 | 预留时长；不单独暴露为指标 |
| `max_reservations` | 16 | 1–4096 | 总预留；`cardmind_relay_limit_reservations` |
| `max_reservations_per_peer` | 1 | 1–64 | 每 Peer 预留数；由 Circuit Relay v2 限制 |
| `max_reservations_per_ip` | 8 | 1–4096 | 每来源 IP 预留数；由 Circuit Relay v2 限制 |
| `max_circuits_per_peer` | 2 | 1–256 | 当前映射为 Circuit Relay v2 的全局 `MaxCircuits`；键名和指标仍为 per_peer，实际不是每 Peer 独立配额；`cardmind_relay_limit_circuits_per_peer` |
| `circuit_duration_seconds` | 300 | 1–86400 | 单电路最长时长；`cardmind_relay_limit_circuit_duration_seconds` |
| `circuit_bytes` | 1048576（1 MiB） | 1–1073741824（1 GiB） | 单方向每电路流量；`cardmind_relay_limit_circuit_bytes` |
| `buffer_size` | 2048 | 512–65536 | 中继缓冲区；`cardmind_relay_limit_buffer_size` |
| `max_streams` | 64 | 1–65536 | 固定 ResourceManager 流边界；`cardmind_relay_limit_max_streams` |
| `max_connections` | 32 | 1–65536 | 固定 ResourceManager 连接边界；`cardmind_relay_limit_max_connections` |
| `max_memory_bytes` | 33554432（32 MiB） | 1048576–8589934592 | 固定 ResourceManager 内存边界；`cardmind_relay_limit_max_memory_bytes` |

默认 `max_reservations_per_ip` 仅 8；nginx 反代后所有客户端共享回环代理 IP，
默认只能保留 8 个预留。反代部署与分机验收须按需在 `limits` 中显式调高该上限。

## 管理端点

管理 HTTP 监听只绑定配置的回环地址，提供两个 GET 端点（`/healthz` 与
`/metrics`）和一个 POST 端点（`/session`）。GET 端点只接受 GET（含 HEAD 在内
的其他方法返回 405 且声明 `Allow: GET`）；`/session` 只接受 POST（其他方法
返回 405 且声明 `Allow: POST`）。其他路径返回 404，WebSocket 监听端口不能
读取管理端点。公网只允许 nginx 把精确 `/session` 反代到 `127.0.0.1:9092`，
`/healthz` 与 `/metrics` 保持仅本机访问。

- `GET /healthz`：200，JSON `{"status":"ok","peer_id":"<公开 PeerID>"}`。
- `GET /metrics`：200，纯文本指标，区分预留、转发连接与双向字节：
  `cardmind_relay_active`、`cardmind_relay_reservations_total`、
  `cardmind_relay_reservations_rejected_total`、
  `cardmind_relay_reservations_active`、
  `cardmind_relay_forwarded_connections_total`、
  `cardmind_relay_forwarded_connections_rejected_total`、
  `cardmind_relay_forwarded_circuits_active`、
  `cardmind_relay_forwarded_bytes_total`、
  `cardmind_relay_forwarded_bytes_source_to_destination_total`、
  `cardmind_relay_forwarded_bytes_destination_to_source_total`。
- POST `/session`：用 license 换取短期 session token；请求体
  `{"license":"<license>","device_id":"<PeerID>"}`。成功返回
  `200 {"token":"<HS256 JWT>","expires_at":<unix>}`；invalid 返回 401
  `{"error":"invalid_license","reason":"revoked|expired|not_found|invalid|device_limit"}`；
  licensing-service 不可达或异常返回 503 `{"error":"licensing_unavailable"}`；
  请求体错误返回 400；请求体上限 16 KiB；签名内部失败返回
  500 `{"error":"session_signing_failed"}`。每次成功请求都生成新的 token；
  旧 token 在自身 `exp` 前继续有效，不会因重新签发而被主动吊销。

管理 HTTP 的请求头读取超时为 5 秒。`/session` 调 licensing-service 的超时为
5 秒、响应上限 64 KiB，且不跟随重定向；非 200、超时、不可达或响应 JSON
不合法都按 `licensing_unavailable` 处理。

上限指标固定为八项：`cardmind_relay_limit_reservations`、
`cardmind_relay_limit_circuits_per_peer`、
`cardmind_relay_limit_circuit_duration_seconds`、
`cardmind_relay_limit_circuit_bytes`、`cardmind_relay_limit_buffer_size`、
`cardmind_relay_limit_max_streams`、`cardmind_relay_limit_max_connections`、
`cardmind_relay_limit_max_memory_bytes`。

## License session 门控

license 门控是可选能力：`RELAY_LICENSE_VERIFY_KEY` 与
`RELAY_SESSION_SIGNING_KEY` 同时缺失时门控禁用，只保留静态 `allowed_peers`
白名单，`POST /session` 返回 503，也不注册认证 stream；但 URL 与项目 ID
仍会被解析校验，非法值同样让进程非零退出。只配其中一个、签名密钥少于
32 原始字节、URL 或项目 ID 非法都会让进程在启动时非零退出。启用时：

- relay 调 licensing-service 的
  `POST {RELAY_LICENSE_URL}/projects/{RELAY_PROJECT_ID}/verify_license`，带
  `Authorization: Bearer <RELAY_LICENSE_VERIFY_KEY>`，请求体含 `license` 与
  `device_id`；只有 `200 + valid=true` 才签发 token。`RELAY_LICENSE_URL`
  默认 `http://127.0.0.1:8930`，必须是绝对 http(s) URL，不能含 userinfo、
  query 或 fragment；`RELAY_PROJECT_ID` 默认 `cardmind`，去空白后须匹配
  `[A-Za-z0-9][A-Za-z0-9._-]{0,63}`。
- token 是手写 HS256 JWT，header `{"alg":"HS256","typ":"JWT"}`；claims 至少含
  `sub`=license、`device_id`=PeerID、`iat`、`exp`=now+24h；`jti` 是随机标识，
  保证同一秒内重复签发也是不同 token。签名密钥是 `RELAY_SESSION_SIGNING_KEY`
  的原始字节，至少 32 字节；不引入 JWT 第三方库。token 最长 16 KiB。
- 客户端拿到 token 后连接 libp2p stream `/cardmind/relay-auth/1.0.0`，发送一行
  `{"token":"<jwt>"}`。relay 验签、验 `exp`，并要求 claims 的 `device_id`
  等于 `stream.Conn().RemotePeer()`；通过才把该 PeerID 与到期时间写入内存
  绑定表并回 `{"ok":true}`。认证流只接受单行 JSON 对象，且对象只能含
  `token` 一个字段；单条消息上限 16 KiB，读写 deadline 各 10 秒。失败回
  `{"ok":false,"reason":"invalid_request|invalid_token|expired|device_mismatch"}`，
  且不绑定。
- ACL 放行静态 `allowed_peers` 或绑定表中未过期的 Peer；`AllowReserve`
  检查请求 Peer，`AllowConnect` 要求源和目标都满足条件。过期绑定按访问
  惰性删除。已经绑定且未过期的 token 不因 licensing-service 随后不可达而
  失效；新的 `/session` 请求始终失败关闭。绑定表只在内存，进程重启后全部
  丢失；签名密钥不变时，exp 前未过期的 token 仍可重新绑定。
- token、license、verify key 与签名密钥都不写日志；错误日志只输出不含敏感值
  的诊断。

## 中继行为与许可边界

- 服务 host 只监听配置的回环 WebSocket 地址，显式配置 WebSocket 传输并仅
  启用 Noise 安全层；不配置发现、bootstrap、自动中继或 NAT 穿透，也不启用
  其他 libp2p 传输。
- 显式安装的 `ConnectionGater` 拒绝 `InterceptPeerDial`、`InterceptAddrDial`
  与出站 `InterceptSecured`；入站连接放行。测试确认中继不能主动拨号连向
  监听目标，只能在既有入站连接上转发。
- 当前服务程序没有连接级日志：正常启动只向 stdout 打印 `peer_id=<公开 PeerID>`，
  启动或配置失败只向 stderr 输出诊断；不记录连接元数据、载荷、私钥或 voucher
  原文。
- 预留公告仅来自配置的 `announce`，回包只包含
  `<announce>/p2p/<relay PeerID>`，不泄露回环或 IP 地址。
- 预留 voucher 由中继身份签名，包含 Relay PeerID、预留 PeerID 与到期时间；
  回包限额与 `circuit_duration_seconds`、`circuit_bytes` 一致。
- 许可按静态 `allowed_peers` 白名单或未过期 session 绑定判定，不基于来源 IP
  或代理 IP；两者都没有的 Peer 的预留、作为源或目标的拨号、未预留目标与非法
  目标均被拒绝，不允许任意代理或绕路。
- 资源上限显式落地：预留/电路/流量/时长进入 Circuit Relay v2 资源与每电路
  限额；`max_reservations_per_ip` 也用作每 ASN 预留上限。`max_streams`、
  `max_connections`、`max_memory_bytes` 通过固定 libp2p ResourceManager
  设置系统、瞬态、服务、中继服务与每 Peer 资源范围。
- 服务不配置发现、bootstrap 或任何公网拨号；仅回环监听，中继转发连接目标须
  为静态白名单内或持有有效未过期 session 绑定、且已预留的 Peer。session 是
  默认授权路径，静态白名单是测试/自用豁免。

## 可验证边界

自动化在本机回环使用真实独立进程与真实仅 WebSocket、Noise 安全层的 libp2p
host 验证以下行为：

- 两个白名单 host 不监听任何直连地址，仅经服务的 `/p2p-circuit` 受限连接；
  双方 `Stat().Limited=true`、`RemoteMultiaddr` 含 `/p2p-circuit`、出站
  `Transport=p2p-circuit`，入站接收端 `ConnState().Security=/noise`。
- 两个方向逐字节交换随机合成数据并比对一致；连接前后对比 `/metrics`，只有
  预留与实际转发类指标发生变化，其余指标保持不变。
- license 门控端到端：fake licensing 返回有效 license 后，两个 WSS host 各自
  经 `/session` 换 token、经 `/cardmind/relay-auth/1.0.0` 绑定、再经
  `/p2p-circuit` 双向交换数据；未绑定 token 的第三个 Peer 预留被拒。绑定后
  licensing-service 返回 5xx 时新 `/session` 为 503，但旧绑定仍可 reserve。
- 预留 voucher、合成载荷、身份私钥原文及其常见编码不出现在服务日志、服务
  工作目录、`TMPDIR` 或测试临时配置/密钥目录的新文件中；服务不落盘内容或
  票据，也不写数据库。
- 方向性转发字节已验证：两方向指标分别增量、合计等于两方向之和、数据阶段
  预留与其他非字节指标不变。
- 资源上限已验证：缺省与自定义 `limits` 由服务配置执行，超额预留、超过
  全局 `MaxCircuits`（配置键 `max_circuits_per_peer`）的并发、超过
  `circuit_bytes` 的流量与达到
  `circuit_duration_seconds` 的电路均按预期拒绝或断开，之后可恢复。
- 测试不抓取中继套接字线字节、不读取中继进程内存、不做内核/磁盘取证；
  “中继不持有明文内容”的结论来自端到端 Noise 加密与受限转发行为。
- 真实双异网、公网 DNS/TLS 终止、真实 nginx 与 systemd 运行由生产部署和
  `relay-probe` 分机验收覆盖；本机回环结果不替代两台真实不同网络主机上的
  验收。生产服务当前健康、PeerID 稳定。

## 打包与部署交接

- 受限离线发布包由仓库根 `scripts/package-release.sh` 生成（默认占位域名
  `relay.example.com`，可选 `--domain <fqdn>` 渲染 announce）；包内模板位于
  `deploy/go/`，完整校验、安装、nginx 增量、探针验收与回滚步骤见
  `docs/go-relay-deploy.md`。
- 发布包不包含源码树、私钥、真实配置、票据、用户路径或调试产物；它包含
  `cardmind-relay` 与 `relay-probe` 二进制、systemd/nginx 模板、严格 JSON
  配置样例、本文件、探针文档、部署文档、`REVISION`、`BUILD_INFO` 与
  `SHA256SUMS`。
- 生产部署使用 `cardmind-relay-go.service`、回环 WebSocket 3341 与管理
  9092；升级时替换版本化二进制并重启，身份文件不变则 PeerID 不变。
