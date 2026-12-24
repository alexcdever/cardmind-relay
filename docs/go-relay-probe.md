# Go 分机验收工具与 WSS 反代等效实测

本文说明 `cmd/relay-probe` 的用途、两端分机执行顺序、命令、输出字段、退出码、
失败边界，以及 WSS+relay-only 的验收方法。生产 Go 服务自 **2026-12-18** 起
运行，release **`1a2d7ae`**，健康检查 PeerID 为 **`12D3KooW…BXmt9`**，状态
**active**。

## 1. 目标与边界

`relay-probe` 在仓库根用 Go 构建，以显式 WSS multiaddr 连接指定中继，两个独立进程（`listen` 与 `dial`）在无直连、无发现、无代理绕行的前提下，经 `/p2p-circuit` 受限中继连接完成一次双向不同长度随机合成数据交换、逐字节回显校验与确认，并输出可机读 JSON 与失败退出码。另外提供标准 WSS 反代等效场景：本机独立 TLS 终止 + 只放行精确根路径 `/` 的 HTTP/1.1 Upgrade 代理。

- 本仓库自动化只覆盖本机回环与合成数据；生产域名与双异网验收按第 4 节在
  两台真实不同网络主机上执行。
- 本机 TLS 终止 + 精确 `/` Upgrade 代理是**等效实测**，不替代生产 nginx 的
  `nginx -t`/reload 记录。
- 生产服务当前 active；本工具用于分机复核与故障复现，不替代运维监控。
- 探针只使用静态 `allowed_peers` 授权：它不调用 `/session`，也不执行
  `/cardmind/relay-auth/1.0.0` 绑定，因此不能用 license session 代替服务端
  白名单；session 授权路径需由实际客户端验证。
- 不修改其他仓库、生产服务或主机配置；不 push、不部署。

## 2. 构建与身份

```bash
go build -mod=readonly -o /tmp/relay-probe ./cmd/relay-probe
go build -mod=readonly -o /tmp/cardmind-relay ./cmd/cardmind-relay
```

身份复用 `internal/identity` 的 Ed25519 规范（与服务 `cardmind-relay init` 完全一致）：

```bash
/tmp/relay-probe keygen -key /abs/private-a/probe.key
```

- 只向 stdout 输出一行公开 PeerID；私钥只在本机私有目录（目录权限 0700、文件 0600）创建，不覆盖已有文件，不打印私钥或私钥内容。
- 生成的身份可被服务 `serve` 与探针 `listen`/`dial` 重启加载并使用同一 PeerID。
- **两端只交换公开 PeerID**（A 的 PeerID 给 B，B 的 PeerID 给 A），私钥文件留在各自机器私有目录，不复制、不通过任何输出/日志/命令行交换。服务白名单 `allowed_peers` 同时包含 A、B（以及任何被明确允许的中继测试身份）。
- 探针拒绝相对/不干净路径、根路径、符号链接目录、权限过宽的目录与已存在文件；生成失败不会留下半截密钥。

## 3. CLI 契约

### 3.1 命令与参数

```text
relay-probe keygen -key <绝对路径>
relay-probe listen -key <私钥文件> -relay <完整 WSS multiaddr 含 /p2p/<relayPeerID>> \
  -peer <预期对端 PeerID> -timeout <时长> [-ca <临时 PEM CA>]
relay-probe dial -key <私钥文件> -relay <完整 WSS multiaddr 含 /p2p/<relayPeerID>> \
  -peer <预期对端 PeerID> -timeout <时长> [-ca <临时 PEM CA>] [-bytes <载荷字节数>]
```

- `-peer`：`listen` 填预期拨号端 B 的公开 PeerID；`dial` 填预期监听端 A 的公开 PeerID。本地、对端与中继 PeerID 必须互不相同。
- `-relay` 只接受两种严格 TLS+WS 形态：
   - 公网形态：`/dns/<占位域名>/tcp/443/tls/ws/p2p/<R>`（也接受 `/dns4`、`/dns6`）；端口必须为 443；域名必须是公网 DNS 语法（拒绝 IP 字面量、全数字 TLD、尾点、非法/空标签、保留用途域如 `.localhost`/`.local`/`.test`/`.invalid`/`.arpa`/`.internal`/`.onion`/`.alt`，保留 `.example` 占位）；不做 DNS 外部解析。
  - 本机反代形态：`/ip4/127.0.0.1/tcp/<临时端口>/tls/sni/<占位域名>/ws/p2p/<R>`（也接受 `/ip6/::1`）；必须带 SNI 与合法公网占位域名。
  - 拒绝明文 `/ws`、缺 TLS、`/wss` 别名、缺或多余 `/p2p/<peer>`、非法 PeerID、HTTP 路径组件、错误端口、非回环 IP 形态。
- `-timeout`：1s–300s（含边界）；`-bytes`：仅 `dial` 支持，默认 4096，范围 64–131072（双向总流量保持在服务默认单方向 1 MiB 限额之内）；`listen` 传 `-bytes` 按未知参数拒绝。
- `-ca`：可选 PEM CA 文件，**仅本机测试用**；不传时使用系统根证书（生产公网域名用系统 CA）。不提供跳过 TLS 校验的开关，任何未知的 `-insecure`/`-skip-verify` 参数按参数错误拒绝。
- 探针启动时清空 `HTTP_PROXY`/`HTTPS_PROXY`/`ALL_PROXY`/`NO_PROXY`（含小写）环境变量，避免本机代理环境把 WSS 连接绕到别处。

### 3.2 输出与退出码

- stdout：每行一个可机读 JSON 对象（NDJSON）。
  - `listen` 先在校验预留 voucher 与公告地址成功后输出 ready 事件行并等待拨号，再在交换成功后输出 result 事件行。
  - `dial` 在完整校验成功后输出 result 事件行。
- stderr：简短状态/错误摘要；成功时输出包含 `path=/p2p-circuit limited=true verified=true` 的摘要行；失败输出固定简短原因；stdout/stderr 均不输出载荷内容、私钥原文/编码或 voucher 原文。
- 退出码：

| 退出码 | 含义 |
|---|---|
| 0 | 两端完整交换与校验成功（`listen` 仅在收到 B 的校验确认并完成最终确认后；`dial` 在完整校验 echo/长度/确认后） |
| 1 | 运行/验证失败：身份加载失败、TLS/证书/SNI 错误、连接中继失败、预留被拒、voucher 或公告校验失败、无预留/错误对端/非白名单、回显不一致/截断、确认超时、中继断开、超时未拨号等 |
| 2 | 参数/用法错误：未知子命令、未知参数、多余位置参数、缺必填参数、非法/超界 timeout/bytes、非法 `-key` 路径形状、非法 `-relay` multiaddr、非法 `-peer`、非法 `-ca` 文件、PeerID 冲突 |

### 3.3 ready 事件字段（`listen` 校验通过后）

示例：

```json
{"event":"ready","role":"listen","peer":"<A>","relay":"<R>","announce_addrs":["/dns/relay.example.com/tcp/443/tls/ws/p2p/<R>"],"voucher_verified":true,"limit_bytes":1048576,"limit_duration_seconds":300}
```

- `voucher_verified` 只有在服务返回的 voucher 经验签通过（签名者为配置的 relay PeerID）、`Relay=<R>`、`Peer=<A>`、到期有效、限额非零之后才为 true。
- `announce_addrs` 必须且只能是一条公网 DNS + `tcp/443` + `tls/ws` + `/p2p/<R>` 地址，与中继占位域名一致；不含回环、IP、私网或 HTTP 路径。

### 3.4 result 事件字段（交换成功）

```json
{"event":"result","role":"dial","peer":"<B>","remote_peer":"<A>","relay":"<R>","path":"/p2p-circuit","limited":true,"transport":"p2p-circuit","security":"/noise","connstate_transport":"p2p-circuit","connstate_security":"","listen_addrs":[],"sent_bytes":4096,"received_bytes":4233,"echoed_bytes":4233,"verified":true}
```

| 字段 | 含义 |
|---|---|
| `role` | `listen` 或 `dial` |
| `peer` / `remote_peer` / `relay` | 本端、对端与中继的公开 PeerID |
| `path` | 固定 `/p2p-circuit`；承载交换协议的实际流连接 `stream.Conn().RemoteMultiaddr()` 含 `/p2p-circuit` |
| `limited` | 必须为 `true`；承载交换协议的实际流连接 `stream.Conn().Stat().Limited` 为 true |
| `transport` | 经 `RemoteMultiaddr` 的电路路径与 `ConnState().Transport` 验证后的逻辑电路路径，固定 `p2p-circuit`（入站上游原始 transport 可为 `tcp` 或 `p2p-circuit`，出站要求原始为 `p2p-circuit`）；不是原始 `ConnState` 字段，原始实测见 `connstate_transport` |
| `security` | 探针 host 仅启用 Noise 的协商配置标识 `/noise`；入站要求实际流连接 `ConnState().Security == /noise` 后才报告，出站依赖 host 仅 Noise 配置与入站验证，不能视为 outbound 原始 `ConnState.Security`；原始实测见 `connstate_security` |
| `connstate_transport` | 从本端承载交换协议的实际流连接 `stream.Conn().ConnState().Transport` 原样复制的权威实测值：`listen` 为 `tcp` 或 `p2p-circuit`（取决于入站连接的原始 transport）、`dial` 为 `p2p-circuit` |
| `connstate_security` | 从本端承载交换协议的实际流连接 `stream.Conn().ConnState().Security` 原样复制的权威实测值：`listen` 为 `/noise`、`dial` 为空字符串 `""` 或 `/noise`（通常为空字符串；JSON 中保留该字段）；不因逻辑 `security` 为 `/noise` 而改写原始值 |
| `listen_addrs` | 直接监听地址列表；探针 host 只有 `/p2p-circuit` 监听，无直连地址，因此为 `[]` |
| `sent_bytes` | 本端生成的合成载荷字节数（A 的长度 = B 长度 + 137） |
| `received_bytes` | 收到的对方合成载荷字节数 |
| `echoed_bytes` | 本端回显并校验的对方载荷字节数（A 回显 B 载荷；B 回显 A 载荷） |
| `verified` | 完整回显/长度/确认握手成功 |

`connstate_*`、`path` 与 `limited` 均以承载交换协议的实际流连接 `stream.Conn()` 为准：`listen` 在收到的交换流上校验；`dial` 在 `h.Connect` 后先对 `ConnsToPeer(expected)` 做连接数量与路径的基本检查（不可绕过），再在 `h.NewStream` 成功取得交换流后，对实际交换流 `stream.Conn()` 做完整校验（预期 peer、有限连接、中继路径、outbound transport/security），候选连接与实际流连接的校验信息不一致时失败，结果字段取自实际交换流而非候选连接。原始字段是权威实测；`transport` 与 `security` 保留原有名称与逻辑断言含义，二者不可混同。两端载荷均为随机合成数据并带固定合成标记（仅用于测试/日志扫描），长度不同；不写盘、不打印内容。

## 4. 两端分机执行顺序与命令

### 4.1 中继服务侧准备（只做一次）

- 生成或加载中继身份（与服务 `init` 相同格式；0600/0700，不覆盖）。
- 写严格 JSON 配置（示例占位域名与回环随机端口）：

```json
{
  "listen": "/ip4/127.0.0.1/tcp/<ws-port>/ws",
  "announce": "/dns/relay.example.com/tcp/443/tls/ws",
  "key_file": "/abs/private-relay/relay.key",
  "management_listen": "127.0.0.1:<mgmt-port>",
  "allowed_peers": ["<A>", "<B>"]
}
```

- 启动 `/tmp/cardmind-relay serve -config <临时严格配置>`，10 秒内访问 `http://127.0.0.1:<mgmt-port>/healthz` 应返回 200 且 `peer_id` 与配置中继 PeerID 一致；失败则停服排查。记录公开中继 PeerID `<R>`。反代后所有客户端共享代理 IP，默认 `max_reservations_per_ip=8`；正式反代部署需按需调高并在 `limits` 中显式评估。
- 记录服务 `/metrics` 基线：拨号前 `cardmind_relay_forwarded_connections_total` 与 `cardmind_relay_forwarded_bytes_total` 应为 0；A 预留后 `cardmind_relay_reservations_total/active` 增加，但转发计数仍为 0。

### 4.2 机器 A（监听端，先启动）

```bash
# 生成 A 身份（只把 stdout 的公开 PeerID 告诉 B；私钥留在本机）
/tmp/relay-probe keygen -key /abs/private-a/a.key

# 公网 WSS 443 形态（生产走系统 CA，不传 -ca）
/tmp/relay-probe listen -key /abs/private-a/a.key \
  -relay /dns/relay.example.com/tcp/443/tls/ws/p2p/<R> \
  -peer <B> -timeout 60s

# 本机反代等效形态（仅测试，-ca 指向本机测试 CA）
/tmp/relay-probe listen -key /abs/private-a/a.key \
  -relay /ip4/127.0.0.1/tcp/<front-port>/tls/sni/relay.example.com/ws/p2p/<R> \
  -peer <B> -timeout 25s -ca /tmp/test-ca.pem
```

A 在校验预留 voucher、限额与公告地址后向 stdout 打印 ready JSON 行并等待；在 `timeout` 内可被 B 拨号，无人拨号或中继断开则非零退出。

### 4.3 机器 B（拨号端，后启动）

```bash
# 生成 B 身份（只把 stdout 的公开 PeerID 告诉 A）
/tmp/relay-probe keygen -key /abs/private-b/b.key

# 公网 WSS 443 形态
/tmp/relay-probe dial -key /abs/private-b/b.key \
  -relay /dns/relay.example.com/tcp/443/tls/ws/p2p/<R> \
  -peer <A> -timeout 60s

# 本机反代等效形态（-bytes 可省略，默认 4096）
/tmp/relay-probe dial -key /abs/private-b/b.key \
  -relay /ip4/127.0.0.1/tcp/<front-port>/tls/sni/relay.example.com/ws/p2p/<R> \
  -peer <A> -timeout 25s -ca /tmp/test-ca.pem
```

先确认 A 已输出 ready 行，再执行 B；B 完成后两端都应退出 0。脚本必须**同时检查两端退出码与 stdout JSON**（`path=/p2p-circuit`、`limited=true`、`transport=p2p-circuit`、`security=/noise`、`listen_addrs=[]`、`verified=true`，并核对实际流连接的原始字段：`listen` 的 `connstate_transport` 为 `tcp` 或 `p2p-circuit`、`connstate_security` 为 `/noise`；`dial` 的 `connstate_transport` 为 `p2p-circuit`、`connstate_security` 为空字符串 `""` 或 `/noise`），并检查服务指标：拨号前转发为 0，成功后转发连接数与双向字节增加；结束后回收两端与中继进程。

## 5. 本机 TLS 终止 + 精确 `/` Upgrade 反代（等效实测）

`integration/probe` 内的独立测试反代与 `/tmp` 独立驱动做了同一组约束验证：

- 反代只在 TLS 握手后读取 HTTP/1.1 请求头；只放行 `GET / HTTP/1.1` 且带非空 `Host`、`Upgrade: websocket`、`Connection` 含 `upgrade` 的请求，代理到回环后端时仍使用路径 `/`；转发 101 后原样泵双向字节。
- 非 WS 的 `GET /`（不带 Upgrade）、`/relay`、`/metrics`、`/healthz`、错误 Upgrade/Connection、缺 Host 等在本机返回 404，**不连接新后端**；测试断言后端连接数保持 0。
- 使用测试 CA 签发的 `relay.example.com` 证书；断言代理收到 SNI=`relay.example.com`、返回 101、后端路径均为 `/`；探针不跳过 TLS 校验：不传 `-ca`、传错误 CA、错误 SNI、错误证书域名均非零退出且不产生成功 JSON。
- 该反代由测试/驱动代码实现并只针对占位域名；**不是真实 nginx 配置，也不代表真实双异网或生产环境已验证**。

## 6. 连接门禁与受限路径

- host 仅启用 WebSocket 传输与 Noise 安全层；`NoListenAddrs`，直接监听地址为空（只存在 `/p2p-circuit` 电路监听）；不启用 mDNS、bootstrap、发现、自动中继或 NAT 穿透/自动转发。
- ConnectionGater 仅允许：到指定中继基础 WSS 地址（公网解析后的同域名 443/tls/sni 形式或本机回环精确地址）的拨号，以及到预期对端、经指定中继的 `/p2p-circuit` 拨号；拒绝其他 Peer、其他中继/地址、未带电路的直连地址；入站只接受带电路的连接且通过 `InterceptSecured` 只允许预期对端。
- 建立交换流时使用 `network.WithAllowLimitedConn` 与 `network.WithNoDial`，避免已有受限连接时 libp2p 重新发起直连拨号；两端都校验承载交换协议的实际流连接 `stream.Conn()` 的对方 PeerID、`Limited=true`、`RemoteMultiaddr` 含 `/p2p-circuit`、逻辑 `transport` 与实际路径；入站再校验 `Security=/noise`；拨号端保留对 `ConnsToPeer(expected)` 连接数量与路径的基本检查，但以实际交换流 `stream.Conn()` 校验并取值，候选连接与实际流不一致时失败。结果 JSON 同时原样输出实际交换流连接的 `connstate_transport` 与 `connstate_security` 作为权威原始实测（`listen` 端 transport 为 `tcp` 或 `p2p-circuit`、security 为 `/noise`；`dial` 端 transport 为 `p2p-circuit`、security 为空字符串或 `/noise`），逻辑 `transport`/`security` 不得改写这些原始值。
- 交换协议（`/cardmind/p04/probe/1.0.0`）：B 发送自身随机合成载荷（带标记）；A 完整读取后发送不同长度随机载荷并回显 B 载荷；B 逐字节比较回显、校验 A 载荷标记与长度后回显 A 载荷并发送带长度校验的 verified 帧；A 校验回显与长度后发 confirmed；B 收确认后发 done 并等待 A 的 final-ack；A 收到 done 后发 final-ack，随后 A/B 以 `CloseWrite` + 等待 EOF 的顺序关闭交换流，确保最终帧送达后才关闭 host。任何截断、错帧、分歧回显、长度不符、确认/完成/final-ack 缺失或超时都返回非零；listener 同时监听中继断开事件并尽快非零退出：断线通知通道在收到匹配 relay 断线事件时关闭一次，context 取消、非 relay 事件或订阅关闭不假报断线，订阅在退出路径关闭。
- 服务 `/metrics` 只增加预留与真实转发类指标；服务日志、服务工作目录/TMPDIR、探针工作目录/TMPDIR 与输出中不出现合成载荷标记、私钥或 voucher 原文（进程结束后清理）。

## 7. 失败路径与网络环境注意

- 参数/用法错误固定退出码 2，且不启动任何连接（测试断言代理后端连接数与服务指标不变）；运行/验证失败固定非零（1），不输出成功 JSON。
- 所有失败（证书错误、错误 SNI、中继未启动或断开、未预留、错误目标 PeerID、非白名单第三身份或未授权拨号、回显分歧/截断、确认超时）都从真实入口驱动并断言非零退出；不会退回直连或使用其他发现方式。
- 网络连通性错误与验证失败在退出码上同属非零（1）：脚本不能因为进程启动/连接建立就判定成功，必须检查两端退出码、result JSON 字段与服务指标；一端失败后另一端可能等待到超时或中继断开才非零，因此脚本必须等待两端并检查两者。
- 生产使用公网 `/dns/<域名>/tcp/443/tls/ws/p2p/<R>` 与系统 CA；`-ca` 仅本机测试，不得把测试 CA 私钥/证书用于生产。公网 DNS 名字、证书 SAN、SNI 与公告域名必须一致；探针只做占位域名语法/保留域校验，不解析 DNS，不代表域名已注册或可达。
- 探针主动清空代理环境变量，因此 HTTP(S)/ALL_PROXY 不会绕过或接管 WSS 连接；若本机网络必须经代理访问公网，探针会直连失败并非零退出，这是预期行为。
- 失败时不得输出私钥、载荷内容或 voucher 原文；测试用密钥只放临时目录，不入 Git，不复制到日志。

## 8. 纯 TCP `p04node` 改造成 WSS+relay-only 清单

CardMind 现有 `p04node` 是 TCP-only、可直连、带 mDNS 的本地验收节点；若改造成与本轮匹配的 WSS+relay-only 形态，需要如下改动（本轮不修改 CardMind 代码）：

1. **传输层**：把仅注册 TCP transport（`tcp.NewTCPTransport`）改为仅 WebSocket transport（`ws.New`，本机测试可用 `ws.WithTLSClientConfig` 信任临时 CA，生产用系统 CA）；不启用 QUIC/WebRTC/TCP 直连。
2. **移除直连监听**：默认/显式 `-listen` 的 TCP 直连地址改为 `NoListenAddrs`，只保留 `/p2p-circuit` 电路监听；删除 `listen` 默认 `/ip4/127.0.0.1/tcp/0` 与直连 dial 候选 `-dial`。
3. **移除发现/自动中继**：删除 `-mdns`、`-mdns-service`、`-mdns-timeout` 与 `mdns.NewMdnsService`、bootstrap/发现/自动中继相关入口；只接受显式 WSS relay multiaddr（含 `/p2p/<relayPeerID>`）。
4. **严格 WSS 地址与 TLS**：公网形态 `/dns/<占位域名>/tcp/443/tls/ws/p2p/<R>`（`/dns4`/`/dns6` 可接受），本机反代 `/ip4/127.0.0.1/tcp/<port>/tls/sni/<占位域名>/ws/p2p/<R>`；拒绝明文 WS、缺 TLS、HTTP 路径、缺/多余 PeerID、错误端口/身份；不提供跳过校验开关；`-ca` 仅本机测试；启动时清空 `HTTP(S)_PROXY`/`ALL_PROXY` 等代理环境变量。
5. **连接门禁**：新增 ConnectionGater：拨号仅允许指定中继基础地址（含公网 DNS 解析后的同域名 SNI 形式）与到预期对端经该中继的 `/p2p-circuit` 电路地址，拒绝其他 Peer/中继/直连地址；入站拒绝非预期 Peer；电路入站只接受 `/p2p-circuit` 路径。
6. **受限连接流**：打开交换流时同时使用 `WithAllowLimitedConn` 与 `WithNoDial`；两端校验实际交换流 `stream.Conn()` 的对端 PeerID、`Limited=true`、`RemoteMultiaddr` 含 `/p2p-circuit`、逻辑 transport 与入站 `Security=/noise`，并原样输出实际交换流的 `connstate_transport`/`connstate_security` 原始实测字段；拨号端不得用先前 `ConnsToPeer` 候选连接代替实际交换流校验，候选连接与实际流不一致时失败；禁止缺失 `WithNoDial` 导致重新直连。
7. **身份与输出**：复用 0600/0700 私钥文件与公开 PeerID 输出，不覆盖、不打印私钥；分机只交换公开 PeerID；支持重启加载同 PeerID；拒绝不安全目录/路径/符号链接。
8. **预留与 voucher**：保留预留握手但校验服务返回的 voucher 由配置 relay PeerID 签名、`Relay`/`Peer` 匹配、到期有效、限额非零；公告地址必须只有公网 DNS+443+TLS+WS（含 `/p2p/<R>`）且与占位域名一致，不含回环/IP/私网；校验通过后才输出 ready。
9. **交换协议与退出语义**：保留有界帧与严格读完整再回复语义；双向随机合成载荷不同长度、逐字节回显与长度确认；A 仅在 B 确认校验成功后退出 0，B 完整校验后退出 0；截断、分歧回显、缺确认/Done、超时、中继断开均非零退出且不输出成功帧；失败时 `stream.Reset()`。
10. **观测与测试改造**：旧 `tap.go` 包装 TCP 外层连接观测明文报文；改成 WSS+TLS 后外层线字节是 TLS 密文，无法再看到应用载荷明文标记，需删除或改为仅统计线字节/连接并依赖服务 `/metrics` 与日志/落盘扫描验证无载荷/私钥/voucher 泄漏；验收测试需把直连/mDNS/回退场景改为 relay-only 等效反代与本机回环场景，同时保留真实跨网作为独立外部项。

## 9. 验证范围与边界

- **本机已验证**：`go test` 真实独立服务进程 + 本机独立 TLS 终止精确 `/` Upgrade 反代 + 真实独立 `relay-probe listen/dial` 进程；真实 WebSocket+Noise `/p2p-circuit` 受限双向交换、JSON 字段、服务指标差分、无落盘/日志泄漏；拒绝路径（中继停止/断开、未预留/错误目标、非白名单第三身份、错误 CA/SNI/证书、分歧回显/截断/确认超时、参数冲突不连接）；Go 全量测试；独立 `/tmp` WSS 驱动。
- **测试网络边界**：自动化测试仅访问回环地址与临时端口；公网 DNS 形态只做参数语法/配置解析校验，参数用例在身份加载阶段即失败，不进入连接或 DNS resolver；全量 Go 测试在仅允许 localhost 出站的 sandbox 下复核通过。
- **生产与外部边界**：生产服务自 **2026-12-18** 起运行，release **`1a2d7ae`**，PeerID **`12D3KooW…BXmt9`**，状态 **active**；真实双异网、公网 DNS、系统 CA 与长期运行由运维按第 4 节复核并记录。本机等效结果不替代这些记录；本文所有域名仍为 `relay.example.com` 占位。

## 10. 发布包与运维交接

- 受限离线发布包入口为仓库根 `scripts/package-release.sh`（默认占位域名 `relay.example.com`，可选 `--domain <fqdn>`）；包内包含本文件、探针二进制与运维交接文档；完整安装、nginx 增量、两机命令、指标判读与回滚步骤见 `docs/go-relay-deploy.md`。
- 发布包执行脚本真实打包、模板静态断言、解包配置的本机同源服务/探针实测与本机等效反代测试；生产侧使用宿主机 nginx 终止 TLS，并按部署文档在两台真实不同网络主机上执行探针。`-ca` 仅本机测试用，生产使用系统 CA；两机只交换公开 PeerID。
