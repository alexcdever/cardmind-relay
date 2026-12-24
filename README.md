# cardmind-relay

CardMind 的受限 libp2p 中继：用 Go 实现的 Circuit Relay v2 服务，为 CardMind
端到端加密同步转发密文。传输层是 WebSocket，安全层是 libp2p Noise，客户端经
`/p2p-circuit` 建立受限电路。中继不终止内容加密、不存储消息、不提供匿名转发，
只服务静态 `allowed_peers` 或持有有效 license session 绑定的 PeerID。

## 生产状态

- Go 服务已于 **2026-12-18** 部署在 **`relay.alexc.cn`**，release **`1a2d7ae`**。
- 健康检查返回的公网 PeerID 为 **`12D3KooW…BXmt9`**，服务状态 **active**。
- 公网入口由宿主机 nginx 终止 TLS 并只转发精确 `/` 的 WebSocket Upgrade 到
  `127.0.0.1:3341`；管理口只监听 `127.0.0.1:9092`，nginx 另外只把精确
  `/session` 反代到该端口，`/healthz` 与 `/metrics` 不经 nginx 暴露。

## 架构

```text
device A ←—— WebSocket + Noise + /p2p-circuit ——→ cardmind-relay
                                                        ↑
device B ←—— WebSocket + Noise + /p2p-circuit ——→       │
                                                  127.0.0.1:3341
                                                        ↑
                                             nginx TLS 443，精确 /
```

- 中继只监听回环：`/ip4/127.0.0.1/tcp/3341/ws` 与 `127.0.0.1:9092`。
- 公网 DNS、TLS 证书、SNI 和 WebSocket 反代都由宿主机 nginx 负责。
- 中继不配置发现、bootstrap、自动中继或 NAT 穿透，不主动拨号到公网。

## 快速开始

要求 Go 1.26 或更新版本。构建与测试：

```bash
go build -mod=readonly -o /tmp/cardmind-relay ./cmd/cardmind-relay
go test -mod=readonly -count=1 -timeout=170s ./...
```

生成本地身份。`init` 只向 stdout 打印公开 PeerID，私钥文件权限为 0600：

```bash
/tmp/cardmind-relay init -key /var/lib/cardmind-relay-go/identity.key
```

准备严格 JSON 配置后启动服务：

```bash
/tmp/cardmind-relay serve -config /etc/cardmind-relay-go/relay.json
```

示例里的 `/var/lib`、`/etc` 是部署路径；本地试跑需换成可写路径，或先准备
目录与权限。

仓库内的 `config/relay.example.json` 与 `deploy/go/relay.example.json` 是同一份
契约模板，含明确非法的占位域名和占位 PeerID；未替换时服务失败关闭：

```json
{
  "listen": "/ip4/127.0.0.1/tcp/3341/ws",
  "announce": "/dns/REPLACE_WITH_PUBLIC_DOMAIN/tcp/443/tls/ws",
  "key_file": "/var/lib/cardmind-relay-go/identity.key",
  "management_listen": "127.0.0.1:9092",
  "allowed_peers": [
    "REPLACE_WITH_ALLOWED_TEST_PEER_ID"
  ]
}
```

配置是严格 JSON：拒绝重复键、未知字段、非法类型、尾随数据与非规范路径。
根字段共六类，其中前五类必填，`limits` 可选；`limits` 省略时使用低内存默认值：

| 字段 | 约束 |
|---|---|
| `listen` | 仅回环 WebSocket，如 `/ip4/127.0.0.1/tcp/3341/ws` |
| `announce` | 公网 DNS + `/tcp/443/tls/ws`，不解析 DNS，只做严格语法与保留域校验 |
| `key_file` | 身份文件绝对规范路径 |
| `management_listen` | 仅回环 `host:port` |
| `allowed_peers` | 非空、无重复的合法 libp2p PeerID 数组 |
| `limits` | 可选严格对象；预留、电路、流量、流、连接与内存上限 |

完整字段、默认值与指标见 [`docs/go-relay.md`](docs/go-relay.md)，协议契约见
[`docs/protocol.md`](docs/protocol.md)。

## systemd

仓库提供 `deploy/go/systemd/cardmind-relay-go.service`。安装到
`/etc/systemd/system/cardmind-relay-go.service` 后：

```bash
# 幂等创建：已存在则保留，避免覆盖生产密钥；空文件表示门控禁用、仅静态白名单。
sudo test -e /etc/cardmind-relay-go/license.env || \
  sudo install -m 0600 -o root -g cardmind-relay /dev/null /etc/cardmind-relay-go/license.env
sudo systemctl daemon-reload
sudo systemctl enable --now cardmind-relay-go.service
sudo systemctl status cardmind-relay-go.service --no-pager
```

单元以非 root 用户 `cardmind-relay` 运行，`ExecStart` 精确为
`/usr/local/lib/cardmind-relay-go/current/cardmind-relay serve -config /etc/cardmind-relay-go/relay.json`，
并通过 `EnvironmentFile=/etc/cardmind-relay-go/license.env` 读取 session
环境变量；该文件必须存在，生产环境必须写出 verify key 与签名密钥，licensing
URL 可省略并使用默认值。空文件只用于保持 license 门控禁用并仅走静态白名单。
单元用
`GOMEMLIMIT=48MiB`、`GOMAXPROCS=1`、`MemoryHigh=64M`、`MemoryMax=96M`
把低内存主机上的占用限制在预算内。完整安装、升级、回滚与白名单撤销步骤见
[`docs/go-relay-deploy.md`](docs/go-relay-deploy.md)。

## nginx

nginx 对精确 `/` 的 HTTP/1.1 WebSocket Upgrade 反向代理到
`127.0.0.1:3341`，保留原始路径；另外只对精确 `/session` 反向代理到
`127.0.0.1:9092`，不暴露 `/healthz` 或 `/metrics`。仓库模板：

- `deploy/go/nginx/cardmind-relay-go-map.conf`（`http { }` 作用域的 map）
- `deploy/go/nginx/cardmind-relay-go-server.conf`（现有 TLS 443 server 内的 include）

修改现有 server 前先备份 `/etc/nginx`，先 `nginx -t` 通过再 reload。
`/healthz` 与 `/metrics` 只在服务器本地通过 `127.0.0.1:9092` 访问，不能经
nginx 暴露；公网唯一的管理入口是精确 `/session`。

## relay-probe 分机验收

分机工具入口为 `go build -mod=readonly -o /tmp/relay-probe ./cmd/relay-probe`。
两台真实不同网络的主机各自 `keygen`，只交换公开 PeerID，在服务端把它俩加入
`allowed_peers`，然后先 listen、后 dial：

```bash
relay-probe keygen -key /var/lib/cardmind-relay-probe/a.key
relay-probe listen -key /var/lib/cardmind-relay-probe/a.key \
  -relay /dns/<生产域名>/tcp/443/tls/ws/p2p/<R> -peer <B> -timeout 60s
relay-probe dial -key /var/lib/cardmind-relay-probe/b.key \
  -relay /dns/<生产域名>/tcp/443/tls/ws/p2p/<R> -peer <A> -timeout 60s
```

只有两端退出码为 0、result JSON 显示 `path=/p2p-circuit`、`limited=true`、
`verified=true`，且服务端转发指标增加，才判定真实转发通过。命令、字段与失败
边界见 [`docs/go-relay-probe.md`](docs/go-relay-probe.md)。

## 发布包

离线发布包由仓库根 `scripts/package-release.sh` 生成，默认占位域名
`relay.example.com`，可用 `--domain <fqdn>` 渲染真实公网域名。脚本先
`go mod verify`，再用 `-mod=readonly -trimpath CGO_ENABLED=0` 构建 linux/amd64
的 `cardmind-relay`、`relay-probe` 与 darwin/arm64 的 `relay-probe`，输出带
`REVISION`、`BUILD_INFO`、`SHA256SUMS` 的 0700 临时目录。模板与清单在
`deploy/go/`，交接步骤见 [`docs/go-relay-deploy.md`](docs/go-relay-deploy.md)。

## Pre-push 门禁

安装一次即可对仓库所有 worktree 生效：

```bash
sh scripts/install-git-hooks.sh
```

门禁只跑 Go：`gofmt -l .`、`go test -mod=readonly -count=1 -timeout=170s ./...`、
`go vet ./...`、`go mod verify`，每条命令有 180 秒硬超时。工具链缺失时点名失败，
不降级、不跳过。自检：

```bash
sh scripts/pre-push-gate-selftest.sh
```

规则全文见 [`docs/pre-push-gate.md`](docs/pre-push-gate.md)。

## 安全边界

- **PeerID 准入**：静态 `allowed_peers` 或有效未过期 session 绑定满足其一即可
  预留、作为源或目标拨号；静态白名单是测试/自用豁免，session 是默认授权路径。
  `AllowReserve` 只检查请求 Peer，`AllowConnect` 要求源和目标都满足；判断不
  基于来源 IP，也不受 nginx 代理 IP 影响。
- **license session**：启用后，普通 Peer 用有效 license 调用
  `POST /session` 换取 24h HS256 token，再在 `/cardmind/relay-auth/1.0.0`
  stream 上绑定真实 PeerID；静态白名单或未过期绑定满足其一即放行，
  reserve 检查请求 Peer，connect 的源和目标都必须满足。
- **无匿名转发**：不存在匿名模式或通配放行；既不在静态白名单、也没有有效未过期
  session 绑定的 Peer，其预留与电路请求被拒绝。
- **不存储内容**：中继只转发 Noise 密文流，没有数据库、消息队列或内容落盘；
  当前没有连接级日志，正常运行时只向 stdout 打印一行 `peer_id=`，启动失败时
  stderr 输出诊断。
- **失败关闭**：licensing-service 不可达或响应异常时新 `/session` 返回 503，
  不签发 token；已有未过期绑定仍可用。session 配置只来自
  `RELAY_LICENSE_VERIFY_KEY`、`RELAY_SESSION_SIGNING_KEY`（≥32 字节）、
  `RELAY_LICENSE_URL`、`RELAY_PROJECT_ID` 环境变量；两把密钥都缺失时门控
  禁用并只保留静态白名单，但 URL 与项目 ID 仍会被解析校验。不要把 license
  字段写进严格 JSON 配置。
- **管理口只回环**：`GET /healthz`、`GET /metrics` 仅绑定 `127.0.0.1:9092`，
  其他方法返回 405；`POST /session` 也只在管理口，其他路径返回 404。

## 历史文档

以下为历史过程稿，均不再适用；其中旧 iroh 协议属于已结束的 Rust/iroh 阶段，
Go 计划与进度是 Go 阶段的记录：

- [旧 iroh 协议（历史）](docs/history/protocol-iroh.md)
- [Go 受限中继计划（历史过程稿）](docs/history/go-relay-plan.md)
- [Go 受限中继进度台账（历史过程稿）](docs/history/go-relay-progress.md)

## License

Dual-licensed under [MIT](LICENSE-MIT) OR [Apache-2.0](LICENSE-APACHE), at
your option.
