# cardmind-relay 协议契约

本文描述当前仓库中 Go 版 `cardmind-relay` 的真实契约。它不描述历史实现；
license session 门控与静态白名单的并存关系是当前契约的一部分。

## 1. 定位

cardmind-relay 是 CardMind 端到端加密同步的**受限 libp2p Circuit Relay v2**。
两端设备通过中继建立受限电路，中继只转发 Noise 密文流，不读取内容、不存储
消息，也不提供匿名转发。

## 2. 传输与协议栈

| 层 | 当前实现 |
|---|---|
| 公网入口 | 宿主机 nginx 终止 TLS 443，只代理精确 `/` 的 WebSocket Upgrade，并只把精确 `/session` 反代到管理口 |
| 中继监听 | `/ip4/127.0.0.1/tcp/3341/ws`（仅回环） |
| 传输 | WebSocket |
| 安全层 | libp2p Noise |
| 中继协议 | libp2p Circuit Relay v2 |
| 电路路径 | `/p2p-circuit` |
| 管理口 | `127.0.0.1:9092`（仅回环） |
| license 门控 | `POST /session` + libp2p `/cardmind/relay-auth/1.0.0` |

服务不启用其他 libp2p 传输，也不配置发现、bootstrap、自动中继、NAT 穿透或
公网拨号。客户端看到的公告地址只有配置的 `announce`，例如
`/dns/relay.example.com/tcp/443/tls/ws`，不会看到回环或 IP 地址。

## 3. 身份与 PeerID

- 中继身份是 Ed25519 密钥，由 `cardmind-relay init -key <绝对路径>` 生成，
  私钥文件权限 0600，目录 0700；`init` 只向 stdout 打印公开 PeerID。
- `serve -config <绝对路径>` 读取同一身份文件，重启后 PeerID 不变。
- 客户端与中继的 PeerID 都是公开信息；私钥不进入配置、日志、发布包或网络。

## 4. 预留与 voucher

客户端向中继发起 Circuit Relay v2 预留。中继在允许预留时返回 voucher：

- voucher 由中继身份签名，绑定 Relay PeerID、预留 PeerID 与到期时间；
- 预留响应另带限额，与配置的 `circuit_duration_seconds`、`circuit_bytes`
  一致；
- 成功预留后，中继在公告地址后附加 `/p2p/<relay PeerID>`，例如
  `/dns/relay.example.com/tcp/443/tls/ws/p2p/<R>`；
- 预留有 TTL，过期或释放后需要重新预留。

voucher 只用于证明中继对本次预留的授权，不是用户内容，也不包含私钥。

## 5. 连接许可与 session 绑定

许可由静态 `allowed_peers` PeerID 白名单或未过期的 session 绑定决定。session
是默认授权路径；静态白名单是测试/自用豁免：

- 静态白名单 Peer 始终能建立预留，并与同样有权限的源/目标建立电路；
- 普通 Peer 通过 `POST /session` 用有效 license 换取 24h HS256 token，再在
  `/cardmind/relay-auth/1.0.0` stream 上把 token 绑定到已由 Noise 验证的
  PeerID；绑定的 `device_id` 必须等于 stream 的真实远端 Peer；
- 绑定未过期时该 Peer 才能预留；`AllowConnect` 要求源和目标都满足静态白名单
  或未过期绑定，单边有权限不能建电路；
- 既不在静态白名单、也没有有效未过期 session 绑定的 Peer，以及未预留目标、
  非法目标与任意公网转发都被拒绝；
- 判断不基于来源 IP，因此 nginx 反代后的共享回环 IP 不会改变白名单语义；
- 不存在匿名模式、通配放行或静默降级。

`allowed_peers` 必须是非空、无重复、合法的 libp2p PeerID 数组。留空、重复或
非法 PeerID 会让服务启动失败关闭。

session 环境变量：`RELAY_LICENSE_VERIFY_KEY` 与
`RELAY_SESSION_SIGNING_KEY`（原始字节至少 32）同时存在才启用；同时缺失则
门控禁用、`POST /session` 返回 503 且不注册认证 stream；只配一半或密钥过短则
启动失败。`RELAY_LICENSE_URL`/`RELAY_PROJECT_ID` 即使门控禁用也会校验，非法值
同样启动失败。
`RELAY_LICENSE_URL` 默认 `http://127.0.0.1:8930`，`RELAY_PROJECT_ID` 默认
`cardmind`。relay 调 licensing-service 的
`POST /projects/{RELAY_PROJECT_ID}/verify_license`，Bearer verify key；只有
`200 + valid=true` 才签发 token。token claims 为 `sub`=license、
`device_id`=PeerID、`iat`、`exp`=now+24h，另有随机 `jti`；只接受
`alg=HS256`、`typ=JWT`。认证流单条消息上限 16 KiB，读写 deadline 各 10 秒；
失败 reason 为 `invalid_request`、`invalid_token`、`expired` 或
`device_mismatch`。绑定表只在内存，进程重启后丢失。

## 6. 限额

`limits` 是可选严格 JSON 对象，省略任一键时使用低内存默认值。限额进入
libp2p ResourceManager 与 Circuit Relay v2 资源控制：

| 配置键 | 作用 |
|---|---|
| `reservation_ttl_seconds` | 预留有效期 |
| `max_reservations` | 全局预留上限 |
| `max_reservations_per_peer` | 每 Peer 预留上限 |
| `max_reservations_per_ip` | 每来源 IP 预留上限；同时用作每 ASN 预留上限 |
| `max_circuits_per_peer` | 当前映射为 Circuit Relay v2 的全局并发电路上限；键名和指标沿用 per_peer，不是每 Peer 独立配额 |
| `circuit_duration_seconds` | 单电路最长时长 |
| `circuit_bytes` | 单方向每电路流量上限 |
| `buffer_size` | 中继缓冲区大小 |
| `max_streams` | 固定 ResourceManager 流上限 |
| `max_connections` | 固定 ResourceManager 连接上限 |
| `max_memory_bytes` | 固定 ResourceManager 内存上限 |

超过预留或连接上限的请求被拒绝；超过 `circuit_bytes` 的流量被截断；达到
`circuit_duration_seconds` 的电路被断开。反代部署时所有客户端共享回环代理
IP，默认 `max_reservations_per_ip=8`，需要更多并发时应在严格 JSON 中显式
调高。

## 7. 管理端点

管理 HTTP 只绑定配置的回环地址，提供两个 GET 端点与一个 POST 端点：

- `GET /healthz`：返回 200 与 JSON
  `{"status":"ok","peer_id":"<公开 PeerID>"}`。
- `GET /metrics`：返回 200 纯文本指标，包含预留、转发连接、双向字节与
  `cardmind_relay_limit_*` 上限。
- `POST /session`：请求 `{"license":"...","device_id":"<PeerID>"}`；成功
  200 `{"token":"<jwt>","expires_at":<unix>}`；invalid 401
  `{"error":"invalid_license","reason":"revoked|expired|not_found|invalid|device_limit"}`；
  licensing-service 不可达/异常 503 `{"error":"licensing_unavailable"}`；
  请求体错误 400；请求体上限 16 KiB；签名内部失败 500
  `{"error":"session_signing_failed"}`。每次成功都生成新 token，且旧 token
  在过期前仍有效。licensing 调用超时 5 秒、响应上限 64 KiB，不跟随重定向。

`/healthz` 与 `/metrics` 的其他 HTTP 方法（包括 `HEAD`、`POST`、`PUT`、
`DELETE`、`OPTIONS`、`PATCH`）返回 405 且声明 `Allow: GET`；`/session`
的其他方法返回 405 且声明 `Allow: POST`；其他路径返回 404。WebSocket 监听
端口不能读取管理端点。公网只允许 nginx 把精确 `/session` 反代到
`127.0.0.1:9092`，`/healthz` 与 `/metrics` 保持仅本机访问。

## 8. 日志与存储

当前版本没有连接级日志：正常启动只向 stdout 输出一行 `peer_id=<公开 PeerID>`，
启动失败时 stderr 输出诊断；不记录载荷、私钥、voucher 原文、license、token、
verify key、签名密钥或用户内容。服务没有数据库、消息队列或内容落盘；session
绑定表只在内存中，唯一持久状态是身份文件、严格 JSON 配置与宿主机证书。

## 9. license 端点与失败关闭

`POST /session` 与 `/cardmind/relay-auth/1.0.0` 是 license 门控的两个入口。
licensing-service 非 200、5xx、超时、不可达或响应不合法时，新 `/session`
一律 503 且不签发 token；已绑定且未过期的 Peer 不受影响。session 配置只来自
环境变量，`relay.json` 的严格 JSON 字段集合不变，`license` 等未知字段仍被
拒绝。门控关闭时只有静态白名单，不静默放行。

## 10. 失败边界

- 配置缺失、未知字段、非法类型、非回环监听、非法 announce 或非法 PeerID：
  启动失败，进程非零退出。
- 身份文件缺失、权限错误、符号链接、内容损坏或非规范编码：启动失败。
- 既无静态白名单也无有效未过期 session 绑定的预留/拨号、未预留目标、目标
  不可达：请求被拒绝，不建立电路。
- 启用门控时，session 请求缺字段、未知字段、非法 PeerID 或超长 body：400，
  且不调用 licensing-service；门控禁用时 `/session` 一律 503。
- license invalid：401；licensing-service 不可达或异常：503，均不签发 token。
- 认证流 token 过期、签名错误、alg 非 HS256、`device_id` 与真实 Peer 不一致
  或缺少 token：不绑定，返回 `{"ok":false}`。
- 中继停止或断开：已建立电路结束，客户端需要重新预留与连接。
- 管理方法或路径不匹配：405 或 404，不泄露服务内部状态。
