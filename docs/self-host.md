# 自托管 cardmind-relay（Go）

本指南从一台空 Linux 主机开始，部署 Go 版受限 libp2p Circuit Relay v2。
服务只监听回环，公网 TLS 由宿主机 nginx 终止。官方生产部署在
`relay.alexc.cn`（release `1a2d7ae`）；下文示例用占位域名
`relay.example.com`，自托管时替换成自己的域名。

## 1. 前提

- 一台有公网 IP 的 Linux 主机（1 核 / 512 MB 可运行）。发布包提供
  linux/amd64 中继二进制；arm64 主机需从源码构建中继。
- 一个指向该主机的域名，例如 `relay.example.com`。
- 防火墙放行 **80/tcp**（certbot 签发）与 **443/tcp**（nginx TLS）。
- 不需要放行 3341/9092：它们只绑定 `127.0.0.1`。
- 构建需要 Go 1.26 或更新版本；运行不依赖 Go 工具链。

## 2. 取得二进制

### 2.1 发布包（推荐）

发布包只提供 linux/amd64 的 `cardmind-relay`；在仓库根执行：

```bash
RELEASE=$(bash scripts/package-release.sh --domain relay.example.com)
# stdout 只有发布目录路径，例如 /tmp/cardmind-relay-release.XXXXXX
cat "$RELEASE/REVISION"
```

### 2.2 源码构建（arm64 或本地开发）

arm64 中继主机，或需要从当前源码构建时，使用独立产物路径：

```bash
go build -mod=readonly -trimpath -o /tmp/cardmind-relay-source ./cmd/cardmind-relay
go build -mod=readonly -trimpath -o /tmp/relay-probe-source ./cmd/relay-probe
```

发布包里的 `relay-probe` 另有 darwin/arm64 版本；它只是分机验收工具，不能
替代 linux/arm64 的中继二进制。

## 3. systemd 路径

### 3.1 用户、目录与二进制（发布包）

```bash
sudo groupadd --system cardmind-relay
sudo useradd --system --gid cardmind-relay \
  --home-dir /var/lib/cardmind-relay-go --no-create-home \
  --shell /usr/sbin/nologin cardmind-relay

RELEASE=$(bash scripts/package-release.sh --domain relay.example.com)
REV=$(cat "$RELEASE/REVISION")
sudo install -d -m 0755 "/usr/local/lib/cardmind-relay-go/releases/$REV"
sudo install -m 0755 "$RELEASE/bin/linux-amd64/cardmind-relay" \
  "/usr/local/lib/cardmind-relay-go/releases/$REV/cardmind-relay"
sudo ln -sfn "releases/$REV" /usr/local/lib/cardmind-relay-go/current

sudo install -d -m 0700 -o cardmind-relay -g cardmind-relay /var/lib/cardmind-relay-go
```

若走第 2.2 节源码构建（例如 arm64），把上面的
`"$RELEASE/bin/linux-amd64/cardmind-relay"` 替换为
`/tmp/cardmind-relay-source`；`REV` 可改用当前源码提交号，其余安装路径不变。

### 3.2 身份

```bash
sudo -u cardmind-relay /usr/local/lib/cardmind-relay-go/current/cardmind-relay \
  init -key /var/lib/cardmind-relay-go/identity.key
```

`init -key` 只向 stdout 打印一行公开 PeerID，私钥文件权限 0600；它不覆盖
已有文件，重启读取同一文件并保持同一 PeerID。

### 3.3 严格 JSON 配置

```bash
sudo install -d -m 0750 -o root -g cardmind-relay /etc/cardmind-relay-go

# 发布包流程（$RELEASE 来自 3.1）：announce 已按 --domain 渲染。
sudo install -m 0640 -o root -g cardmind-relay \
  "$RELEASE/config/relay.example.json" /etc/cardmind-relay-go/relay.json

# 源码构建流程：改用仓库模板（下面会手动替换 announce 占位域名）。
# sudo install -m 0640 -o root -g cardmind-relay \
#   config/relay.example.json /etc/cardmind-relay-go/relay.json

sudoedit /etc/cardmind-relay-go/relay.json
```

如果发布包用你的真实域名（`--domain <你的域名>`）生成，`announce` 已是该
域名，只需把 `REPLACE_WITH_ALLOWED_TEST_PEER_ID` 换成明确允许的公开 PeerID
数组；如果按上面的默认示例用 `--domain relay.example.com` 生成，或使用源码
模板，还要把 `announce` 改成你的公网域名。

```json
{
  "listen": "/ip4/127.0.0.1/tcp/3341/ws",
  "announce": "/dns/relay.example.com/tcp/443/tls/ws",
  "key_file": "/var/lib/cardmind-relay-go/identity.key",
  "management_listen": "127.0.0.1:9092",
  "allowed_peers": [
    "12D3KooWExamplePeerID"
  ]
}
```

配置是严格 JSON：拒绝重复键、未知字段、非法类型、尾随数据、非回环监听和
非法 PeerID。任一字段不合法都会失败关闭，进程非零退出；不会回退到匿名模式。
`relay.json` 不包含任何 license 字段；session 配置只来自环境变量，未知 JSON
字段仍会被拒绝。

### 3.3.1 license session 环境变量（安装时必须创建）

systemd 单元强制 `EnvironmentFile=/etc/cardmind-relay-go/license.env`，因此每个
systemd 安装路径都必须先创建该文件；缺失会让单元启动失败。文件权限 0600 或
0640，属主 root、组 `cardmind-relay`，不得进入仓库：

```bash
# 幂等：已存在则保留；空文件表示门控禁用，生产随后用 sudoedit 填值。
sudo test -e /etc/cardmind-relay-go/license.env || \
  sudo install -m 0600 -o root -g cardmind-relay /dev/null /etc/cardmind-relay-go/license.env
sudoedit /etc/cardmind-relay-go/license.env
```

```ini
RELAY_LICENSE_VERIFY_KEY=<licensing verify key>
RELAY_SESSION_SIGNING_KEY=<at least 32 raw bytes>
RELAY_LICENSE_URL=http://127.0.0.1:8930
RELAY_PROJECT_ID=cardmind
```

- `RELAY_LICENSE_VERIFY_KEY` 与 `RELAY_SESSION_SIGNING_KEY` 必须同时配置；
  只配一半、签名密钥少于 32 原始字节、URL/项目 ID 非法都会启动失败非零退出。
- 文件本身必须存在；空文件表示两个必填项都缺失，门控禁用，只保留静态
  `allowed_peers`，`POST /session` 返回 503。生产必须写出 verify key 与签名
  密钥；licensing URL 可省略并使用默认 `http://127.0.0.1:8930`，
  `RELAY_PROJECT_ID` 默认 `cardmind`；两把密钥不能留空。
- `RELAY_LICENSE_URL` 默认 `http://127.0.0.1:8930`，
  `RELAY_PROJECT_ID` 默认 `cardmind`。
- token 是 24h HS256 JWT，客户端用 `POST /session` 换取后，必须在
  `/cardmind/relay-auth/1.0.0` stream 上绑定到自己的 PeerID 才能 reserve。

### 3.4 证书与 nginx

```bash
sudo apt install certbot nginx
# standalone 模式需要独占 80/tcp；先停 nginx，签发后再启动。
sudo systemctl stop nginx
sudo certbot certonly --standalone -d relay.example.com
```

如果 80/tcp 被其他服务占用，先停止占用它的服务，或改用 webroot 模式；不要在
nginx 仍监听 80 时运行 `--standalone`。

在现有域名的 TLS 443 `server { }` 中手工加入 server 片段 include；map 片段只
能放在 `http { }` 作用域，server 片段只放在现有 server 块内。发布包流程用
`$RELEASE/deploy/nginx/` 下的文件：

```bash
sudo cp -a /etc/nginx "/var/backups/nginx-$(date +%Y%m%d%H%M%S)"
sudo install -d -m 0755 /etc/nginx/snippets
sudo install -m 0644 "$RELEASE/deploy/nginx/cardmind-relay-go-map.conf" \
  /etc/nginx/conf.d/cardmind-relay-go-map.conf
sudo install -m 0644 "$RELEASE/deploy/nginx/cardmind-relay-go-server.conf" \
  /etc/nginx/snippets/cardmind-relay-go-server.conf
```

在现有域名的 TLS 443 `server { }` 内、原有 `error_page` 指令附近手工加入：

```nginx
include /etc/nginx/snippets/cardmind-relay-go-server.conf;
```

两份模板只代理精确 `/` 的 WebSocket Upgrade 到 `127.0.0.1:3341`，并额外把
精确 `/session` 反代到 `127.0.0.1:9092`；不代理 `/healthz`、`/metrics` 或
`/session/`。源码构建流程把上面的
`$RELEASE/deploy/nginx/` 换成仓库的 `deploy/go/nginx/`。

```bash
sudo nginx -t
# 证书已签发且配置检查通过后再启动 nginx，让 443 对外服务。
sudo systemctl start nginx
```

### 3.5 systemd 单元

确认 3.3.1 已创建 `/etc/cardmind-relay-go/license.env`；本节不再重复创建，以免
覆盖已写入的生产密钥。

```bash
sudo install -m 0644 "$RELEASE/deploy/systemd/cardmind-relay-go.service" \
  /etc/systemd/system/cardmind-relay-go.service
sudo systemctl daemon-reload
sudo systemctl enable --now cardmind-relay-go.service
sudo systemctl status cardmind-relay-go.service --no-pager
```

源码构建流程改用仓库的 `deploy/go/systemd/cardmind-relay-go.service`。

单元以非 root 用户运行，`ExecStart` 为
`/usr/local/lib/cardmind-relay-go/current/cardmind-relay serve -config /etc/cardmind-relay-go/relay.json`；
`EnvironmentFile=/etc/cardmind-relay-go/license.env` 强制存在，该文件缺失会启动
失败，空文件仅表示门控禁用；
资源预算为 `GOMAXPROCS=1`、`GOMEMLIMIT=48MiB`、`MemoryHigh=64M`、
`MemoryMax=96M`。升级时把新二进制放进新的 `releases/<REV>/`，切换 `current`
符号链接后重启。

### 3.6 本机检查

```bash
curl -fsS http://127.0.0.1:9092/healthz
curl -fsS http://127.0.0.1:9092/metrics
# 启用门控后，本机验证失败关闭（缺少 license 的请求应为 400）：
curl -sS -o /dev/null -w '%{http_code}\n' -X POST http://127.0.0.1:9092/session
sudo ss -ltnp | grep -E ':(3341|9092)\b'
```

只应看到 `127.0.0.1:3341` 与 `127.0.0.1:9092`。不要用公网接口或 nginx 暴露
管理端点；公网只允许 nginx 把精确 `/session` 反代到 `127.0.0.1:9092`，
`/healthz` 与 `/metrics` 保持仅本机访问。

## 4. 容器路径

仓库的 `Dockerfile` 构建静态二进制，`docker-compose.yml` 使用 host 网络保持
回环语义。容器不发布 80/443，也不发布 3341/9092；公网 TLS 仍由宿主机 nginx
终止。

```bash
# 首次挂载的命名卷可能由 root 拥有；先一次性修属主，保证 UID 10001 可写。
# 本机没有 Docker daemon，这一步未在本机实测；执行后确认 init 成功。
docker compose run --rm --user 0 --entrypoint chown relay \
  -R 10001:10001 /var/lib/cardmind-relay-go

# 再生成身份到命名卷。relay-identity 是 compose 中唯一的身份持久化位置。
docker compose run --rm --entrypoint /usr/local/bin/cardmind-relay relay \
  init -key /var/lib/cardmind-relay-go/identity.key

# 直接编辑仓库里的 config/relay.example.json（它不是密钥）：
# 替换 announce 占位域名与 allowed_peers 占位 PeerID，然后启动。
docker compose up -d --build
docker compose logs -f relay
```

- 配置挂载：`./config/relay.example.json:/etc/cardmind-relay-go/relay.json:ro`。
  直接编辑这个文件即可；如需私有副本，只改 Compose 挂载的左侧路径，右侧容器
  路径保持 `/etc/cardmind-relay-go/relay.json` 不变。
- 配置无需保密，但容器以 UID 10001 运行，挂载文件必须让该 UID 可读：
  例如 `chmod 0644` 或 `chown 10001`；主机上权限为 0600 的文件在容器内读不到。
- 身份持久化：只使用命名卷 `relay-identity`，挂到
  `/var/lib/cardmind-relay-go`；不要额外创建绑定挂载目录。
- 容器示例没有挂载 `license.env`，也没有设置 `RELAY_*` 环境变量，因此
  session 门控默认禁用，只按 `allowed_peers` 放行。需要启用时在 compose 的
  `environment:` 中传入 verify key 与签名密钥（URL/项目 ID 可选）；不要把
  密钥写进 `relay.json` 或镜像。
- 宿主机 nginx 仍按第 3.4 节代理到 `127.0.0.1:3341`。

容器与 systemd 二选一，不要同时启动两个使用同一回环端口的实例。

## 5. 分机验收

在两台真实不同网络的主机 A、B 上分别操作。先把同一发布包放到两台主机，并在
每台机器安装探针、创建私有身份目录：

```bash
# 把发布包放到分机后，按实际解包路径设置。
RELEASE=/path/to/cardmind-relay-release.XXXXXX

sudo install -d -m 0700 -o "$(id -un)" -g "$(id -gn)" /var/lib/cardmind-relay-probe
# Linux amd64 分机：
sudo install -m 0755 "$RELEASE/bin/linux-amd64/relay-probe" /usr/local/bin/relay-probe
# macOS arm64 分机：改用下面这行。
# sudo install -m 0755 "$RELEASE/bin/darwin-arm64/relay-probe" /usr/local/bin/relay-probe
```

探针按分机平台选 `bin/linux-amd64/relay-probe` 或
`bin/darwin-arm64/relay-probe`。源码构建流程改用 `/tmp/relay-probe-source`，
或在两台机器上先安装该产物。然后两台各自生成身份，只交换公开 PeerID，并把
两者加入服务端 `allowed_peers` 后重启服务：

```bash
relay-probe keygen -key /var/lib/cardmind-relay-probe/a.key
relay-probe listen -key /var/lib/cardmind-relay-probe/a.key \
  -relay /dns/relay.example.com/tcp/443/tls/ws/p2p/<R> -peer <B> -timeout 60s
relay-probe dial -key /var/lib/cardmind-relay-probe/b.key \
  -relay /dns/relay.example.com/tcp/443/tls/ws/p2p/<R> -peer <A> -timeout 60s
```

先启动 A 并等待 ready，再启动 B。两端退出 0 且 result JSON 显示
`path=/p2p-circuit`、`limited=true`、`verified=true` 才算通过；完整字段、失败
路径与指标判读见 [`docs/go-relay-probe.md`](go-relay-probe.md)。

## 6. 运维与升级

- **日志**：`journalctl -u cardmind-relay-go.service -f`；当前版本没有连接级日志，
  正常启动只写 `peer_id=<R>`，启动失败时写诊断；不记录 license、token、
  verify key、签名密钥、载荷或私钥。
- **指标**：`curl -fsS http://127.0.0.1:9092/metrics`；关注预留、转发连接、
  双向字节与 `cardmind_relay_limit_*` 上限。
- **存储**：服务不存储消息、票据或数据库；唯一持久状态是身份文件和配置。
- **升级**：安装新 `releases/<REV>/cardmind-relay`，切换 `current`，重启服务；
  身份文件不变则 PeerID 不变。
- **回滚**：切回旧 `current` 并重启；nginx 配置用备份恢复后 `nginx -t` 再
  reload。
- **白名单撤销**：从 `allowed_peers` 移除 PeerID，重启服务（不支持热加载）。

## 7. 安全边界

- 静态 `allowed_peers` 或有效未过期 session 绑定满足其一即可预留、作为源或
  目标拨号；静态白名单是测试/自用豁免，session 是默认授权路径。不存在匿名
  模式或任意公网转发。
- 启用 license 门控后，静态白名单或未过期 session 绑定二者满足其一才放行；
  普通 Peer 必须先用有效 license 换 token，再通过认证流把 token 绑定到真实
  PeerID。新 `/session` 在 licensing-service 不可达时失败关闭。
- 服务只监听回环，公网入口必须由 nginx 终止 TLS；WebSocket 只转发精确 `/`
  的 Upgrade。
- nginx 额外只反代精确 `/session` 到 `127.0.0.1:9092`，`/healthz` 与
  `/metrics` 不暴露。
- 中继不存储内容、不读取 Noise 密文，也不主动拨号到公网。
- 不要往 `relay.json` 写入 license 字段；session 配置只放
  `/etc/cardmind-relay-go/license.env`。
- `relay-probe` 只用于验收，不提供跳过 TLS 校验的开关；生产使用系统 CA。
