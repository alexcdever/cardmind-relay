# Go 中继运维部署交接

本文随受限离线发布包分发，供 OpenClaw/运维在目标主机上执行。Go 服务已于
**2026-12-18** 部署，release **`1a2d7ae`**，健康检查返回的公网 PeerID 为
**`12D3KooW…BXmt9`**，状态 **active**。本文与仓库内的配置模板只使用占位域名
`REPLACE_WITH_PUBLIC_DOMAIN`（打包默认渲染为 `relay.example.com`）；发布包在
打包时按 `--domain` 把真实域名渲染进包内 `config/relay.example.json` 与
`BUILD_INFO`，不会把真实域名写进仓库内的配置模板或示例配置。

## 0. 当前状态与本文范围

- 生产服务运行在宿主机 nginx 之后：nginx 终止 TLS 443，只把精确 `/` 的
  WebSocket Upgrade 转发到 `127.0.0.1:3341`；管理口只监听
  `127.0.0.1:9092`，但精确 `/session` 由 nginx 反代到该管理口，`/healthz` 与
  `/metrics` 仍只允许服务器本地访问。
- 发布包与本文的自动化验证覆盖：打包脚本真实执行、严格 JSON 模板失败关闭、
  本机回环服务与探针实测、systemd/nginx 模板静态断言。
- 真实 nginx 的 `nginx -t`/reload、systemd 安装启动、Linux amd64 二进制运行
  与两台真实不同网络主机的双异网交换由运维按本文执行并记录；本仓库的自动化
  只做本机等效验证，不替代目标环境记录。
- Go 服务使用独立单元名 `cardmind-relay-go.service`、回环 WebSocket 3341 与
  管理 9092；配置与身份目录为 `/etc/cardmind-relay-go` 与
  `/var/lib/cardmind-relay-go`。

## 1. 从源码生成发布包并校验（仓库根）

```bash
cd <仓库根>
bash scripts/package-release.sh
# 等价于默认占位域名
bash scripts/package-release.sh --domain relay.example.com

# 生产打包时由操作者在打包主机上传入真实域名（不写入仓库）：
# out=$(bash scripts/package-release.sh --domain <生产域名> 2>/tmp/package-release.err)
```

- 脚本为 Bash strict 模式；`--domain <fqdn>` 可选，默认 `relay.example.com`，只接受小写公网 DNS 语法，拒绝 IP 字面量、全数字 TLD、保留用途域（`localhost`/`local`/`test`/`invalid`/`arpa`/`internal`/`onion`/`alt`）、大写、空/非法标签、选项注入与路径穿越；不做外部 DNS 解析。
- 脚本先执行 `go mod verify`，再用 `-mod=readonly` 与 `CGO_ENABLED=0 -trimpath` 交叉构建 linux/amd64 `cardmind-relay`、linux/amd64 `relay-probe`、darwin/arm64 `relay-probe`；构建读取当前工作树，`REVISION` 只取当前 HEAD，脚本不检查未提交改动，打包前应确保工作区干净。脚本继承调用者的模块/构建缓存与 `GOTOOLCHAIN` 设置（离线打包时由调用者设为 `local`），不修改 `go.mod`/`go.sum`（两者 SHA-256 记入 `BUILD_INFO` 并在构建前后比对）。
- 成功时用 `mktemp -d` 在 `/tmp` 创建唯一 0700 目录（不覆盖已有目录）；**stdout 只输出一行发布目录绝对路径**，进度写 stderr；任何失败都非零退出、清理半成品、stdout 不打印路径。
- 发布包只显式选择以下载荷（目录 0700、文本 0600、二进制 0700），不含源码树、私钥、真实配置、票据、用户路径、调试产物或旧服务：

```text
bin/linux-amd64/cardmind-relay
bin/linux-amd64/relay-probe
bin/darwin-arm64/relay-probe
config/relay.example.json
deploy/systemd/cardmind-relay-go.service
deploy/nginx/cardmind-relay-go-map.conf
deploy/nginx/cardmind-relay-go-server.conf
docs/go-relay.md
docs/go-relay-probe.md
docs/go-relay-deploy.md
REVISION
BUILD_INFO
SHA256SUMS
```

- `config/relay.example.json` 是严格 JSON：`announce` 按 `--domain` 渲染为 `/dns/<domain>/tcp/443/tls/ws`（仓库模板中为 `REPLACE_WITH_PUBLIC_DOMAIN`，打包后是 `/dns/relay.example.com/tcp/443/tls/ws`），`key_file` 固定为 `/var/lib/cardmind-relay-go/identity.key`，`listen` 固定 `/ip4/127.0.0.1/tcp/3341/ws`，`management_listen` 固定 `127.0.0.1:9092`，`allowed_peers` 保留明确非法占位符 `REPLACE_WITH_ALLOWED_TEST_PEER_ID`；未填写时服务启动失败关闭，不能匿名放行。
- `REVISION` 是完整 Git 提交号；`BUILD_INFO` 记录提交号、构建时间、Go 版本、`module_verify=ok`、构建标志、目标架构与渲染域名；`SHA256SUMS` 覆盖除自身外的全部载荷文件，可逐项校验。

```bash
cd /tmp/cardmind-relay-release.XXXXXX   # 发布包根目录（含 REVISION 与 SHA256SUMS）
sha256sum -c SHA256SUMS                 # Linux
shasum -a 256 -c SHA256SUMS             # macOS
cat REVISION
cat BUILD_INFO
stat -c '%a %n' . ./* ./*/* 2>/dev/null || ls -la
```

## 2. 服务器安装：非 root 用户、版本化路径、身份、严格配置与 systemd

以下命令在 Linux amd64 服务器上由操作者手工执行；不自动执行、不安装到本仓库开发机。

### 2.1 专用非 root 用户/组与版本化安装路径

```bash
sudo groupadd --system cardmind-relay
sudo useradd --system --gid cardmind-relay \
  --home-dir /var/lib/cardmind-relay-go --no-create-home \
  --shell /usr/sbin/nologin cardmind-relay
getent passwd cardmind-relay
getent group cardmind-relay

RELEASE=/tmp/cardmind-relay-release.XXXXXX
REV=$(cat "$RELEASE/REVISION")
sudo install -d -m 0755 "/usr/local/lib/cardmind-relay-go/releases/$REV"
sudo install -m 0755 "$RELEASE/bin/linux-amd64/cardmind-relay" \
  "/usr/local/lib/cardmind-relay-go/releases/$REV/cardmind-relay"
sudo ln -sfn "releases/$REV" /usr/local/lib/cardmind-relay-go/current
```

- 二进制安装路径为版本化的 `/usr/local/lib/cardmind-relay-go/releases/<REV>/cardmind-relay`，通过 `/usr/local/lib/cardmind-relay-go/current/cardmind-relay` 使用当前版本；systemd `ExecStart` 固定引用该路径。

### 2.2 服务器本地生成持久身份（只输出公开 PeerID）

```bash
sudo install -d -m 0700 -o cardmind-relay -g cardmind-relay /var/lib/cardmind-relay-go
sudo -u cardmind-relay /usr/local/lib/cardmind-relay-go/current/cardmind-relay \
  init -key /var/lib/cardmind-relay-go/identity.key
```

- `cardmind-relay init -key /var/lib/cardmind-relay-go/identity.key` 只向 stdout 打印一行**公开 PeerID**（记为 `<R>`）；私钥文件 `/var/lib/cardmind-relay-go/identity.key` 仅保存在服务器本地，目录 0700、文件 0600，属主 `cardmind-relay`。
- 私钥不打印、不复制到别处、不通过命令行/日志/配置交换、不进入发布包或仓库；`init` 不覆盖已有文件，重启服务读取同一文件并保持同一 PeerID；损坏、权限不对、符号链接或内容非规范的私钥文件会失败关闭并正常非零退出。
- 不要重复运行 `init` 期望轮换身份；若私钥丢失，需要重新生成并让客户端更新中继 PeerID。不要在验收输出中抓取或打印私钥内容。

### 2.3 严格 JSON 配置与白名单

```bash
sudo install -d -m 0750 -o root -g cardmind-relay /etc/cardmind-relay-go
sudo install -m 0640 -o root -g cardmind-relay \
  "$RELEASE/config/relay.example.json" /etc/cardmind-relay-go/relay.json
sudoedit /etc/cardmind-relay-go/relay.json
```

配置为严格 JSON（拒绝重复键、未知字段、尾随数据、旧版遗留字段、非绝对/不规范路径），固定关键字段：

```json
{
  "listen": "/ip4/127.0.0.1/tcp/3341/ws",
  "announce": "/dns/relay.example.com/tcp/443/tls/ws",
  "key_file": "/var/lib/cardmind-relay-go/identity.key",
  "management_listen": "127.0.0.1:9092",
  "allowed_peers": ["REPLACE_WITH_ALLOWED_TEST_PEER_ID"]
}
```

- `--domain` 渲染说明：打包时用 `--domain <fqdn>` 会把仓库模板中的 `REPLACE_WITH_PUBLIC_DOMAIN` 渲染为 announce `/dns/<domain>/tcp/443/tls/ws`。如果发布包用占位域名 `relay.example.com` 生成，正式使用前请用正式域名重新打包（推荐），或在服务器上把 announce 改为 `/dns/<正式域名>/tcp/443/tls/ws`，保持与 nginx 证书、SNI、客户端 `-relay` multiaddr 完全一致。
- `allowed_peers`：**必须**把 `REPLACE_WITH_ALLOWED_TEST_PEER_ID` 替换为明确允许的测试 PeerID 字符串数组（例如分机 A 与 B 的公开 PeerID，见第 4 节）；静态白名单是测试/自用豁免，session 是默认授权路径。无有效 session 绑定的非白名单 Peer 的预留、作为源或目标的拨号都会被拒绝。留空数组、保留非法占位符、重复项或非法 PeerID 都会配置失败导致启动失败关闭，不存在匿名或通配放行。
- `allowed_peers` 是静态豁免；启用 license 门控后，普通 Peer 还可通过
  `/session` 换取 24h token 并在 `/cardmind/relay-auth/1.0.0` 绑定后获得准入。
  `relay.json` 的字段集合不变，不要写入任何 license 字段。
- 公开 `announce` 固定为公网 DNS + `tcp/443/tls/ws`，不包含回环地址；服务自身只监听回环 WebSocket 与管理回环地址。
- 反代共享 IP 时所有客户端到中继的来源 IP 都是回环：预留按此共享 IP 计数，默认 `max_reservations_per_ip=8`，见第 5 节按需在严格 JSON 中显式配置 `limits` 并重启。
- 可在启动 systemd 前强制前台检查（看到 `peer_id=<R>` 后 Ctrl-C；配置有错会立即非零退出且不回显敏感值）：

```bash
sudo -u cardmind-relay /usr/local/lib/cardmind-relay-go/current/cardmind-relay \
  serve -config /etc/cardmind-relay-go/relay.json
```

### 2.4 安装并启动 systemd 单元

```bash
# 幂等创建：已存在则保留；空文件=门控禁用，生产按第 6 节填写两把密钥
# （licensing URL 可省略，使用默认值）。
sudo test -e /etc/cardmind-relay-go/license.env || \
  sudo install -m 0600 -o root -g cardmind-relay /dev/null /etc/cardmind-relay-go/license.env
sudoedit /etc/cardmind-relay-go/license.env

sudo install -m 0644 "$RELEASE/deploy/systemd/cardmind-relay-go.service" \
  /etc/systemd/system/cardmind-relay-go.service
sudo systemctl daemon-reload
sudo systemctl enable --now cardmind-relay-go.service
sudo systemctl status cardmind-relay-go.service --no-pager
sudo journalctl -u cardmind-relay-go.service -n 50 --no-pager
```

单元关键项（与 `deploy/go/systemd/cardmind-relay-go.service` 一致）：

```ini
User=cardmind-relay
Group=cardmind-relay
ExecStart=/usr/local/lib/cardmind-relay-go/current/cardmind-relay serve -config /etc/cardmind-relay-go/relay.json
EnvironmentFile=/etc/cardmind-relay-go/license.env
Environment=GOMEMLIMIT=48MiB
Environment=GOMAXPROCS=1
LimitCORE=0
LimitNOFILE=32768
TasksMax=128
MemoryHigh=64M
MemoryMax=96M
KillSignal=SIGTERM
TimeoutStopSec=10
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
CapabilityBoundingSet=
AmbientCapabilities=
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
PrivateDevices=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
RestrictRealtime=true
UMask=0077
ReadOnlyPaths=/etc/cardmind-relay-go /var/lib/cardmind-relay-go
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX
```

- 资源预算：目标主机 1 核、总内存 957 MiB、约 320 MiB 可用余量；Go 服务实测 RSS 约 24 MiB。单元用 `GOMAXPROCS=1`、`GOMEMLIMIT=48MiB`、`MemoryHigh=64M`、`MemoryMax=96M` 把服务和 libp2p 默认 `max_memory_bytes=32MiB` 约束在余量内（96 MiB 硬上限仍给系统与其他服务留出超过 200 MiB 余量）；若实测内存变化，可调整但不得超过余量并重新静态核对。
- `CapabilityBoundingSet=` 为空且无 `CAP_NET_BIND_SERVICE`（新服务只绑定高位回环端口 3341/9092，不需要特权端口）；`NoNewPrivileges=true`、`ProtectSystem=strict`、`ProtectHome=true`、`PrivateTmp=true`、`UMask=0077`、`LimitCORE=0` 与只读路径隔离；管理端口 9092 仅绑定 `127.0.0.1`，除精确 `/session` 外严禁通过公网/nginx 暴露管理端点（`/healthz` 与 `/metrics` 保持仅本机访问）。
- `KillSignal=SIGTERM` 与 `TimeoutStopSec=10`：服务收到 SIGTERM 在 10 秒内退出并回收端口；`Restart=on-failure` 与 `RestartSec=5` 处理异常退出；启动配置/身份错误会立即非零退出并失败关闭。

### 2.5 本机健康与指标检查

```bash
curl -fsS http://127.0.0.1:9092/healthz
curl -fsS http://127.0.0.1:9092/metrics
# 启用门控后：缺字段应为 400；licensing 不可达时有效请求应为 503。
curl -sS -o /dev/null -w '%{http_code}\n' -X POST http://127.0.0.1:9092/session
sudo ss -ltnp | grep -E ':(3341|9092)\b' || sudo ss -ltn
```

- `/healthz` 必须返回 200，JSON 为 `{"status":"ok","peer_id":"<R>"}`，与 `init -key` 打印的公开 PeerID 一致且多次请求稳定。
- `/metrics` 必须返回 200 文本，包含 `cardmind_relay_limit_*` 上限、预留指标 `cardmind_relay_reservations_total`/`cardmind_relay_reservations_active`、转发指标 `cardmind_relay_forwarded_connections_total`/`cardmind_relay_forwarded_bytes_total` 以及分方向 `cardmind_relay_forwarded_bytes_source_to_destination_total`/`cardmind_relay_forwarded_bytes_destination_to_source_total`；初始转发与预留计数为 0。
- 监听检查应只看到 `127.0.0.1:3341` 与 `127.0.0.1:9092`；不要用公网接口访问管理端口。
- `sudo systemctl stop cardmind-relay-go.service` 应正常退出；`sudo systemctl restart cardmind-relay-go.service` 后 `/healthz` 的 `<R>` 不变。

## 3. nginx 增量（现有域名 TLS 443 server）

只对现有域名的 TLS 443 `server { }` 块做最小合并；不改证书、续期、其他 `server` 或其他 `location`，非 WS 根请求与其他路径保持原有处理。

### 3.1 先备份

```bash
BACKUP=/var/backups/nginx-cardmind-relay-go-$(date +%Y%m%d%H%M%S)
sudo install -d -m 0700 "$BACKUP"
sudo cp -a /etc/nginx/. "$BACKUP/"
```

### 3.2 安装两部分片段（http 作用域 map 与 server 内 include 分开）

```bash
sudo install -d -m 0755 /etc/nginx/snippets
sudo install -m 0644 "$RELEASE/deploy/nginx/cardmind-relay-go-map.conf" \
  /etc/nginx/conf.d/cardmind-relay-go-map.conf
sudo install -m 0644 "$RELEASE/deploy/nginx/cardmind-relay-go-server.conf" \
  /etc/nginx/snippets/cardmind-relay-go-server.conf
```

- `cardmind-relay-go-map.conf` 只包含 `map` 指令，必须位于 `http { }` 作用域（Debian/Ubuntu 的 `/etc/nginx/conf.d/*.conf` 通常已在 `http { }` 内自动 include；若发行版不自动 include，请把 map 放到 `/etc/nginx/snippets/cardmind-relay-go-map.conf` 并在 nginx.conf 的 `http { }` 块中显式 `include`；绝不可放进 `server { }`）。
- `cardmind-relay-go-server.conf` 只包含 server 块内的 `error_page`/`if`/命名 `location @cardmind_relay_go_ws`，在现有域名的 TLS 443 `server { }` 中、现有 `error_page` 指令附近加入：

```nginx
include /etc/nginx/snippets/cardmind-relay-go-server.conf;
```

- 合并注意：片段用 `error_page 418 = @cardmind_relay_go_ws;` 作为内部标记加命名 location。如果原 `server` 已有 `error_page 418` 或需要保留其他 `error_page` 行，必须保留原有 error_page 的语义（合并而不是覆盖；如冲突可在片段中一致地换用未使用的状态码，同时保留原 `error_page`），并把 include 放在原有 `error_page` 相邻位置。不要改写证书、续期、其他 location 或非 WS 根请求的现有处理。
- 行为约束：map 只匹配 HTTP/1.1、方法 GET、原始与规范化路径均为 exact `/`（无查询串）、Host 非空、`Upgrade: websocket` 且 `Connection` 中含 upgrade token 的请求；server 片段只代理 exact `/` 到 `127.0.0.1:3341`，`proxy_pass http://127.0.0.1:3341;` 不带 URI 后缀以保留原始 `/`，使用 `proxy_http_version 1.1;`，并设置 `Host`、`Upgrade` 与 `Connection: upgrade` 头、网关连接/读写超时、`proxy_buffering off; proxy_cache off;` 与 `access_log off;` 不记录敏感数据/查询；非 WS 根请求、`/relay` 等其他路径保持原有处理。
- `location = /session` 是唯一反代到 management 的入口：它只匹配精确
  `/session`（不是 `/session/`），`proxy_pass http://127.0.0.1:9092;`，
  使用 `proxy_http_version 1.1;`、`Host`、`X-Real-IP`、`X-Forwarded-*` 头、
  15 秒读写超时、`proxy_buffering off; proxy_cache off;` 与 `access_log off;`。
  不代理 `/healthz`、`/metrics` 或 `/session/`，也不得添加通配 location。

### 3.3 语法检查与加载

```bash
sudo nginx -t
sudo systemctl reload nginx
```

- 必须先 `nginx -t` 通过再 `reload`；若 `nginx -t` 失败不要 reload，立即按第 7 节恢复备份。reload 后检查 nginx 错误日志与原有站点/`/relay` 响应未变。
- **验证边界**：本仓库的自动化只做本机等效验证；生产 nginx 的 `nginx -t`、reload 与失败回滚由 OpenClaw/运维在备份后按本节执行并记录。`integration/probe/wss_proxy_test.go` 的 `TestWSSProxyListenReservationReadyAndTimeout` 是本机独立 TLS 终止 + 精确 `/` Upgrade 的等效反代测试（见 `docs/go-relay-probe.md` 第 5 节），不能替代生产 nginx 记录。

## 4. 分机探针验收（两台真实不同网络主机）

准备：从发布包安装对应架构的探针二进制（必须与 `REVISION` 同版本）：

```bash
sudo install -m 0755 "$RELEASE/bin/linux-amd64/relay-probe" /usr/local/bin/relay-probe
# macOS arm64 主机：
sudo install -m 0755 "$RELEASE/bin/darwin-arm64/relay-probe" /usr/local/bin/relay-probe
```

验收必须在两台**真实不同网络**的主机 A、B 上执行；不要把同局域网、同一台机器回环或本机模拟当作真实双异网。本仓库的自动化只在回环做等效实测；生产双异网由两台主机按本节执行并记录。生产使用公网 DNS、真实系统 CA 与 TLS 443；`-ca` 仅本机测试用，生产不要传；探针不提供跳过 TLS 校验的开关，并会清空代理环境变量。

### 4.1 两端各自生成本地私钥，只交换公开 PeerID

机器 A（先监听端）：

```bash
sudo install -d -m 0700 -o "$(id -un)" -g "$(id -gn)" /var/lib/cardmind-relay-probe
relay-probe keygen -key /var/lib/cardmind-relay-probe/a.key
```

机器 B（后拨号端）：

```bash
sudo install -d -m 0700 -o "$(id -un)" -g "$(id -gn)" /var/lib/cardmind-relay-probe
relay-probe keygen -key /var/lib/cardmind-relay-probe/b.key
```

- `keygen` 只向 stdout 打印一行**公开 PeerID**（A 的输出记为 `<A>`，B 的输出记为 `<B>`）；私钥文件留在各自机器 `/var/lib/cardmind-relay-probe/`（目录 0700、文件 0600），不打印、不复制、不通过命令行/日志/包/仓库交换。
- 两端只交换公开 PeerID：把 `<A>` 告诉 B，把 `<B>` 告诉 A；同时记录中继公开 PeerID `<R>`（来自服务器 `init` 输出或 `/healthz`）。

### 4.2 服务端加入白名单并重启

在 `/etc/cardmind-relay-go/relay.json` 的 `allowed_peers` 数组中同时加入 `<A>` 与 `<B>`（严格 JSON 字符串，不要加重复项；保留此前明确允许的测试 PeerID），然后重启并核对：

```bash
sudo systemctl restart cardmind-relay-go.service
sudo systemctl status cardmind-relay-go.service --no-pager
curl -fsS http://127.0.0.1:9092/healthz
```

- 期望 `/healthz` 仍返回同一公开 PeerID `<R>`；配置错误会启动失败关闭，`journalctl -u cardmind-relay-go.service` 可看到不含敏感值的错误。
- 白名单是双向限制：本探针流程要求 A、B 都在 `allowed_peers` 中。`relay-probe`
  当前不调用 `/session`、也不执行 `/cardmind/relay-auth/1.0.0` 绑定，因此不能
  用 license session 代替本流程的白名单；session 授权路径需由实际客户端验收。
  未获得任一授权的第三身份不得连接成功。

### 4.3 机器 A 先 listen，机器 B 后 dial

机器 A（先启动并等待 ready；使用完整 `/dns/<domain>/tcp/443/tls/ws/p2p/<R>` multiaddr）：

```bash
relay-probe listen -key /var/lib/cardmind-relay-probe/a.key \
  -relay /dns/relay.example.com/tcp/443/tls/ws/p2p/<R> \
  -peer <B> -timeout 60s
```

机器 B（确认 A 已输出 ready 行后再启动）：

```bash
relay-probe dial -key /var/lib/cardmind-relay-probe/b.key \
  -relay /dns/relay.example.com/tcp/443/tls/ws/p2p/<R> \
  -peer <A> -timeout 60s
```

- 正式执行时把 `relay.example.com` 换成发布包 `--domain` 渲染并与证书一致的真实域名；只接受显式 TLS+WS multiaddr，不传测试 CA，`-timeout` 范围 1s–300s；`dial` 可选 `-bytes`（默认 4096，范围 64–131072）。
- 两端都必须退出 0；任何 TLS/证书/SNI、中继未启动、未预留、错误目标、未授权（不在静态白名单且无有效绑定）、回显不一致、截断、超时或断线均为非零（运行/验证失败退出 1；参数/用法错误退出 2）。不要因进程启动或只看到 ready 就判成功；必须等待两端退出并同时检查退出码、stdout JSON 与服务指标。
- A 的 ready 行预期字段：`event":"ready"`、`role":"listen"`、`peer":"<A>"`、`relay":"<R>"`、`voucher_verified:true`、`announce_addrs` 为唯一一条 `/dns/relay.example.com/tcp/443/tls/ws/p2p/<R>`（不含回环/IP 地址）、`limit_bytes` 与 `limit_duration_seconds` 非零。
- 两端 result 行预期字段：`event":"result"`、`path":"/p2p-circuit"`、`limited:true`、`transport":"p2p-circuit"`、`security":"/noise"`、`listen_addrs:[]`、`verified:true`；原始 `connstate_transport` 与 `connstate_security` 取实际流连接的值：`listen` 的 transport 为 `tcp` 或 `p2p-circuit`、security 为 `/noise`，`dial` 的 transport 为 `p2p-circuit`、security 为空字符串 `""` 或 `/noise`（字段保留）；`sent_bytes`/`received_bytes`/`echoed_bytes` 均非零且 A 的载荷长度 = B 的载荷长度 + 137 字节，双方逐字节校验一致。stdout/stderr 不应出现载荷内容、私钥或 voucher 原文。

### 4.4 指标判读（预留与真实转发区分）

在服务器本地读取 `curl -fsS http://127.0.0.1:9092/metrics`：

- 拨号前：`cardmind_relay_forwarded_connections_total` 与 `cardmind_relay_forwarded_bytes_total` 应为 0。
- A 完成预留、B 尚未 dial 时：`cardmind_relay_reservations_total` 与 `cardmind_relay_reservations_active` 增加 1，但转发连接与转发字节仍为 0——这只是预留，不代表发生过转发。
- 两端完整成功后：`cardmind_relay_forwarded_connections_total` 增加 1；`cardmind_relay_forwarded_bytes_source_to_destination_total` 与 `cardmind_relay_forwarded_bytes_destination_to_source_total` 都增加，且 `cardmind_relay_forwarded_bytes_total` 等于两方向之和；结束后预留释放/过期使 `cardmind_relay_reservations_active` 回落，失败目标若配置正确不应增加转发指标。只有两端退出 0 + result JSON `path=/p2p-circuit`、`limited=true`、`verified=true` + 上述转发指标增量三者同时成立，才可判真实转发通过；`/healthz`、`/metrics` 只从服务器本地访问，不经 nginx 暴露（公网仅精确 `/session` 经 nginx 反代）。

## 5. 反代共享 IP 与 limits 运维注意

- 默认 `max_reservations_per_ip=8`（默认总 `max_reservations=16`）。经 nginx 反向代理后所有客户端来源 IP 都是回环 `127.0.0.1`，这些客户端共享同一个 IP 配额，默认最多只能有 8 个预留，不是按真实客户端 IP 分别计数。
- `max_circuits_per_peer` 当前实际映射为 Circuit Relay v2 的全局
  `MaxCircuits`，不是每 Peer 独立配额；调整时按全局并发电路数评估。
- 需要更多并发测试客户端时，在 `/etc/cardmind-relay-go/relay.json` 中显式加入严格 JSON `limits`（所有字段为范围内的整数，未知/零值会被拒绝），例如同时提高每 IP 与总预留上限，然后重启服务：

```json
"limits": {
  "max_reservations": 32,
  "max_reservations_per_ip": 32
}
```

- 调整前按目标主机内存余量评估总预留、并发电路与 `max_memory_bytes` 等上限；不要误以为反代会把真实客户端 IP 传给服务。模板默认不写 `limits`，使用服务默认低内存值。

## 6. 许可与 License session 门控边界

- 静态白名单：`allowed_peers` 中显式列出的测试 PeerID 始终可以预留和双向拨号；不存在匿名模式，不静默降级为匿名放行，不提供未授权任意公网转发；服务只监听回环，由现有 nginx 终止 TLS 后转发精确 `/` WebSocket。
- session 是默认授权路径，静态白名单是测试/自用豁免。license 门控（可选）：
  `RELAY_LICENSE_VERIFY_KEY` 与
  `RELAY_SESSION_SIGNING_KEY`（≥32 原始字节）同时存在时启用；同时缺失则
  禁用且 `POST /session` 返回 503；只配一半、密钥过短、URL/项目 ID 非法则
  启动失败非零退出。`RELAY_LICENSE_URL` 默认 `http://127.0.0.1:8930`，
  `RELAY_PROJECT_ID` 默认 `cardmind`。
- systemd 安装必须创建 `EnvironmentFile=/etc/cardmind-relay-go/license.env`；
  空文件表示门控禁用、仅静态白名单，生产必须写出 verify key 与签名密钥；
  licensing URL 可省略并使用默认 `http://127.0.0.1:8930`，
  `RELAY_PROJECT_ID` 默认 `cardmind`。
- `/session` 只接受 `{"license":"...","device_id":"<PeerID>"}`，成功返回
  24h HS256 token 与 `expires_at`；invalid 401 且 reason 受白名单映射；
  licensing-service 不可达/异常 503；请求错误 400。只有 `200 + valid=true`
  才签发。已有未过期绑定不因 licensing-service 后不可达而失效。
- 客户端必须再把 token 发到 `/cardmind/relay-auth/1.0.0`，relay 验签、验
  `exp`、要求 `device_id` 等于 stream 真实 PeerID 后才写内存绑定。ACL 对
  reserve 与 connect 的源/目标都要求静态白名单或未过期绑定。
- 不要在严格 JSON 配置里写 license 字段（未知字段会被拒绝）；session 配置
  只放 `/etc/cardmind-relay-go/license.env`。日志不记录 license、token、
  verify key 或签名密钥。

## 7. 回滚与白名单撤销

### 7.1 停止新服务、恢复 nginx、移除单元

```bash
sudo systemctl disable --now cardmind-relay-go.service
sudo systemctl reset-failed cardmind-relay-go.service || true

sudo rm -f /etc/nginx/conf.d/cardmind-relay-go-map.conf \
  /etc/nginx/snippets/cardmind-relay-go-server.conf
sudo cp -a "$BACKUP/." /etc/nginx/
sudo nginx -t
sudo systemctl reload nginx

sudo rm -f /etc/systemd/system/cardmind-relay-go.service
sudo systemctl daemon-reload
```

`/etc/cardmind-relay-go/license.env` 与其他配置、身份文件按运维保留策略处理；
撤销 license 门控时把该文件清空并重启，即回到仅静态白名单。不要删除该文件：
systemd 单元强制读取它，删除后服务无法启动。

- `BACKUP` 来自第 3.1 节备份目录；恢复 `/etc/nginx/` 会还原原有 `server` 配置、证书、续期与其他 location；`nginx -t` 失败则不要 reload，先排查并保留现有配置。
- 回滚只移除 `cardmind-relay-go` 的单元、nginx 片段与二进制入口；新服务目录、配置和身份文件是否清理按运维保留策略处理，私钥文件不要复制或外传。
- 若 `nginx -t` 在首次接入时失败，不要 reload，直接执行上述恢复备份步骤并确认 `nginx -t` 通过后 reload。

### 7.2 白名单撤销（无需卸载服务）

- 从 `/etc/cardmind-relay-go/relay.json` 的 `allowed_peers` 中移除被撤销的公开 PeerID（保持严格 JSON，不要留重复项，也不要留空数组导致配置失败关闭），执行 `sudo systemctl restart cardmind-relay-go.service` 使白名单生效（不支持热加载）；读取重启后的 `http://127.0.0.1:9092/healthz` 确认公开 PeerID `<R>` 未变，并复测被撤销 Peer 的探针非零退出且转发指标不增加。

## 8. 运维验收记录

- 生产服务自 **2026-12-18** 起运行，release **`1a2d7ae`**，`/healthz` 返回的公开 PeerID 为 **`12D3KooW…BXmt9`**，状态 **active**；nginx 在宿主机终止 TLS，只代理精确 `/` 的 WebSocket Upgrade，并额外只反代精确 `/session` 到管理口；管理口保持回环，`/healthz` 与 `/metrics` 不经 nginx 暴露。
- 运维在目标主机与两台真实不同网络主机复核时，在内部记录：日期、发布包 `REVISION` 与 `SHA256SUMS` 校验结果、服务器 `/healthz` 公开 PeerID `<R>`、`/metrics` 前后差值、nginx 备份路径与 `nginx -t` 结果、两机公开 PeerID `<A>`/`<B>`、两端退出码与 result JSON 关键字段（`path=/p2p-circuit`、`limited=true`、`connstate_transport`/`connstate_security`、`verified=true`、字节数）、回滚与白名单撤销是否演练。
