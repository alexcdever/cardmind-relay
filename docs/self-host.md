# 自托管 cardmind-relay（Go）

本指南从一台空 Linux 主机开始，部署 Go 版受限 libp2p Circuit Relay v2。
服务只监听回环，公网 TLS 由宿主机 nginx 终止。官方生产部署在
`relay.alexc.cn`（release `1a2d7ae`）；下文示例用占位域名
`relay.example.com`，自托管时替换成自己的域名。

## 1. 前提

- 一台有公网 IP 的 Linux 主机（x86_64 或 arm64），1 核 / 512 MB 可运行。
- 一个指向该主机的域名，例如 `relay.example.com`。
- 防火墙放行 **80/tcp**（certbot 签发）与 **443/tcp**（nginx TLS）。
- 不需要放行 3341/9092：它们只绑定 `127.0.0.1`。
- 构建需要 Go 1.26 或更新版本；运行不依赖 Go 工具链。

## 2. 取得二进制

从发布包安装（推荐）：

```bash
bash scripts/package-release.sh --domain relay.example.com
# stdout 输出 /tmp/cardmind-relay-release.XXXXXX
```

或从源码构建：

```bash
go build -mod=readonly -trimpath -o /tmp/cardmind-relay ./cmd/cardmind-relay
go build -mod=readonly -trimpath -o /tmp/relay-probe ./cmd/relay-probe
```

## 3. systemd 路径

### 3.1 用户、目录与二进制

```bash
sudo groupadd --system cardmind-relay
sudo useradd --system --gid cardmind-relay \
  --home-dir /var/lib/cardmind-relay-go --no-create-home \
  --shell /usr/sbin/nologin cardmind-relay

REV=1a2d7ae
sudo install -d -m 0755 "/usr/local/lib/cardmind-relay-go/releases/$REV"
sudo install -m 0755 /tmp/cardmind-relay \
  "/usr/local/lib/cardmind-relay-go/releases/$REV/cardmind-relay"
sudo ln -sfn "releases/$REV" /usr/local/lib/cardmind-relay-go/current

sudo install -d -m 0700 -o cardmind-relay -g cardmind-relay /var/lib/cardmind-relay-go
```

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
sudo install -m 0640 -o root -g cardmind-relay \
  config/relay.example.json /etc/cardmind-relay-go/relay.json
sudoedit /etc/cardmind-relay-go/relay.json
```

把 `REPLACE_WITH_PUBLIC_DOMAIN` 换成你的公网域名，把
`REPLACE_WITH_ALLOWED_TEST_PEER_ID` 换成明确允许的公开 PeerID 数组：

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

### 3.4 证书与 nginx

```bash
sudo apt install certbot nginx
sudo certbot certonly --standalone -d relay.example.com
```

在现有域名的 TLS 443 `server { }` 中按
`deploy/go/nginx/cardmind-relay-go-server.conf` 加入 include，并把
`deploy/go/nginx/cardmind-relay-go-map.conf` 放到 `http { }` 作用域；两份模板
只代理精确 `/` 的 WebSocket Upgrade 到 `127.0.0.1:3341`，不代理
`/healthz` 或 `/metrics`。

```bash
sudo cp -a /etc/nginx "/var/backups/nginx-$(date +%Y%m%d%H%M%S)"
sudo nginx -t
sudo systemctl reload nginx
```

### 3.5 systemd 单元

```bash
sudo install -m 0644 deploy/go/systemd/cardmind-relay-go.service \
  /etc/systemd/system/cardmind-relay-go.service
sudo systemctl daemon-reload
sudo systemctl enable --now cardmind-relay-go.service
sudo systemctl status cardmind-relay-go.service --no-pager
```

单元以非 root 用户运行，`ExecStart` 为
`/usr/local/lib/cardmind-relay-go/current/cardmind-relay serve -config /etc/cardmind-relay-go/relay.json`，
资源预算为 `GOMEMLIMIT=48MiB`、`MemoryHigh=64M`、`MemoryMax=96M`。升级时把新
二进制放进新的 `releases/<REV>/`，切换 `current` 符号链接后重启。

### 3.6 本机检查

```bash
curl -fsS http://127.0.0.1:9092/healthz
curl -fsS http://127.0.0.1:9092/metrics
sudo ss -ltnp | grep -E ':(3341|9092)\b'
```

只应看到 `127.0.0.1:3341` 与 `127.0.0.1:9092`。不要用公网接口或 nginx 暴露
管理端点。

## 4. 容器路径

仓库的 `Dockerfile` 构建静态二进制，`docker-compose.yml` 使用 host 网络保持
回环语义。容器不发布 80/443，也不发布 3341/9092；公网 TLS 仍由宿主机 nginx
终止。

```bash
# 先生成身份到命名卷。relay-identity 是 compose 中唯一的身份持久化位置。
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
- 身份持久化：只使用命名卷 `relay-identity`，挂到
  `/var/lib/cardmind-relay-go`；不要额外创建绑定挂载目录。
- 宿主机 nginx 仍按第 3.4 节代理到 `127.0.0.1:3341`。

容器与 systemd 二选一，不要同时启动两个使用同一回环端口的实例。

## 5. 分机验收

在两台真实不同网络的主机 A、B 上分别生成身份，只交换公开 PeerID，并把两者
加入服务端 `allowed_peers` 后重启服务：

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

- **日志**：`journalctl -u cardmind-relay-go.service -f`；只记录连接元数据，
  不记录 token、载荷或私钥。
- **指标**：`curl -fsS http://127.0.0.1:9092/metrics`；关注预留、转发连接、
  双向字节与 `cardmind_relay_limit_*` 上限。
- **存储**：服务不存储消息、票据或数据库；唯一持久状态是身份文件和配置。
- **升级**：安装新 `releases/<REV>/cardmind-relay`，切换 `current`，重启服务；
  身份文件不变则 PeerID 不变。
- **回滚**：切回旧 `current` 并重启；nginx 配置用备份恢复后 `nginx -t` 再
  reload。
- **白名单撤销**：从 `allowed_peers` 移除 PeerID，重启服务（不支持热加载）。

## 7. 安全边界

- 只有 `allowed_peers` 中的 PeerID 能预留、作为源或目标拨号；不存在匿名模式
  或任意公网转发。
- 服务只监听回环，公网入口必须由 nginx 终止 TLS 并只转发精确 `/`。
- 中继不存储内容、不读取 Noise 密文，也不主动拨号到公网。
- 当前尚未实现 license 门控或 licensing-service 对接；不要写入不存在的
  license 字段。
- `relay-probe` 只用于验收，不提供跳过 TLS 校验的开关；生产使用系统 CA。
