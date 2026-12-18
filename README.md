# cardmind-relay

> **实现状态说明（Go 新版与旧版 Rust 并存）**：仓库保留旧版 Rust iroh-relay 实现（本文其余旧说明、`cargo` 命令、`config/*.toml`、`deploy/`、`Dockerfile`、`docs/protocol.md`、`docs/self-host.md` **仅适用于旧版 Rust 实现**，均按原样保留，不代表 Go 新版行为）。新版 Go 受限 libp2p Circuit Relay v2 服务入口为 `go build -o <临时文件> ./cmd/cardmind-relay`，当前现状、配置、边界见 [`docs/go-relay.md`](docs/go-relay.md)；分机验收工具入口为 `go build -mod=readonly -o <临时文件> ./cmd/relay-probe`，用法、分机顺序、输出字段、失败边界与旧纯 TCP `p04node` 改造清单见 [`docs/go-relay-probe.md`](docs/go-relay-probe.md)；三轮计划与进度见 [`docs/go-relay-plan.md`](docs/go-relay-plan.md) 与 [`docs/go-relay-progress.md`](docs/go-relay-progress.md)。Go 新版目前仅完成本机回环与本地等效反代自验，尚未部署，真实双异网未验证。受限离线发布包入口为 `scripts/package-release.sh`（默认占位域名 `relay.example.com`，可选 `--domain <fqdn>`），部署模板位于 `deploy/go/`，完整手工校验、安装、nginx 增量、探针验收与回滚步骤见 [`docs/go-relay-deploy.md`](docs/go-relay-deploy.md)；当前未部署，真实 nginx/systemd 与 Linux 二进制运行未验证，外部核验未开始。

Pure forwarding relay for [CardMind](https://github.com/alexcdever) E2EE sync,
built on [iroh-relay](https://github.com/n0-computer/iroh) 1.4.x.

**Zero storage. Zero content visibility.** The relay forwards TLS ciphertext
between devices at the connection level. It cannot read user content — not
because of a policy promise, but because the end-to-end encryption keys never
leave user devices and the relay never terminates the payload encryption.
There is no database, no data directory, nothing to back up and nothing to
seize. Legally it is a *mere conduit*.

Anyone can run this exact implementation: self-hosted, third-party free
anonymous relays, or the official CardMind deployment (same code, plus the
auth middleware enabled).

## Architecture

```
device A ←——→ cardmind-relay ←——→ device B
              (TLS ciphertext only)

official deployment adds:
  relay —— verify_license / revocations ——→ licensing-service (loopback)
  (every call authenticated with a verification-tier Bearer key;
   session tokens are minted by the relay itself, with its own key)
```

- `iroh-relay` speaks the stock iroh relay protocol: HTTPS `/relay` WebSocket,
  `/ping` probes, `/generate_204` captive portal, UDP QUIC address discovery.
- `cardmind-relay` adds: strict TOML configuration with fail-fast validation,
  hot-reloading manual certificates, ACME support, per-connection metadata
  logging (redacted), and the optional session-token auth middleware.

## Quick start（仅旧版 Rust 实现）

```bash
cargo install --git https://github.com/alexcdever/cardmind-relay

# minimal plaintext config for local testing:
printf 'http_bind_addr = "127.0.0.1:3340"\n' > relay.toml
cardmind-relay --config relay.toml --check   # validate
cardmind-relay --config relay.toml           # run
```

Production deployment with TLS: **[docs/self-host.md](docs/self-host.md)**
(binary/systemd and Docker paths, certbot integration, verification steps).

## Connecting from CardMind（仅旧版 Rust 协议；Go 新版见 docs/go-relay.md）

Point the client at your relay URL (custom relay mode):

```
https://relay.example.com
```

With auth enabled (official relay), the client first exchanges its
license for a 30-day session token at the relay's `POST /session`
endpoint: the relay verifies the license once against licensing-service
(`verify_license`, authenticated with a verification-tier API key),
then **signs the session token itself** — session tokens are the relay's
own credentials, never minted or seen by licensing-service. The client then
presents the session token as a standard `Authorization: Bearer` header on
the relay handshake (`RelayConfig::with_auth_token` in iroh ≥ 1.4). See
[docs/protocol.md](docs/protocol.md) for the full token flow.

## Deployment modes（仅旧版 Rust 实现）

| mode | config | use case |
|---|---|---|
| anonymous | no `[auth]` section | self-hosted / third-party free relay (default) |
| enforced | `[auth]` + `auth_service_url` | official CardMind relay (license verification) |
| mock | `[auth]` without `auth_service_url` | local development only — never expose publicly |

## Configuration reference（仅旧版 Rust 配置；Go 新版严格 JSON 配置见 docs/go-relay.md）

All fields validated at startup; invalid combinations are fatal errors with
explicit messages. Unknown fields are rejected.

### top level

| key | type | default | meaning |
|---|---|---|---|
| `http_bind_addr` | socket addr | `[::]:80` | plain HTTP listener (captive portal probe; everything when TLS is off) |
| `log_level` | string | `info` | tracing env-filter; overridden by a valid `RUST_LOG` environment variable |
| `metrics_bind_addr` | socket addr | — | optional iroh aggregate metrics endpoint |
| `rate_limit_bytes_per_second` | positive integer | — | optional per-client receive rate limit; zero is rejected |

### `[tls]` — omit entirely for plaintext local testing only

| key | type | default | meaning |
|---|---|---|---|
| `https_bind_addr` | socket addr | required | HTTPS relay endpoint |
| `mode` | `manual` \| `letsencrypt` | required | certificate source |
| `cert_path` / `key_path` | path | — | PEM files, manual mode; re-read every 24h (renewals need no restart) |
| `hostnames` | list | — | ACME domains, letsencrypt mode |
| `contact` | list | `[]` | ACME contacts, e.g. `mailto:admin@example.com` |
| `acme_cache_dir` | path | — | required in letsencrypt mode (avoids re-issue on restart) |
| `acme_staging` | bool | `false` | use the Let's Encrypt staging directory |

Cross-field rules are fatal: `manual` requires `cert_path` + `key_path` and
rejects `hostnames`; `letsencrypt` requires `hostnames` + `acme_cache_dir` and
rejects `cert_path`/`key_path`.

### `[quic]`

| key | type | default | meaning |
|---|---|---|---|
| `bind_addr` | socket addr | — | UDP address for QUIC address discovery; requires `[tls]` |

### `[auth]` — omit for anonymous free relay

| key | type | default | meaning |
|---|---|---|---|
| `project_id` | string | — | project id in licensing-service (enforced mode) |
| `session_signing_key` | string | — | relay's own HS256 session key, UTF-8, `hex:…` or `file:…`; `CARDMIND_SESSION_SIGNING_KEY` env overrides |
| `auth_service_url` | string | — | licensing-service base URL; empty/absent = mock mode |
| `auth_service_api_key` | string | — | verification-tier Bearer key (global relay key or the project's verify key), `file:…` supported; `CARDMIND_AUTH_SERVICE_API_KEY` env overrides. Required in enforced mode |
| `session_endpoint_port` | int | 3341 | `POST /session` exchange endpoint port (verifies once via licensing-service, then mints locally) |
| `revocation_poll_secs` | int | 60 | revocation list poll interval |

In enforced mode `project_id`, `session_signing_key` and
`auth_service_api_key` are mandatory; in mock mode every `[auth]` field is
optional and nothing is verified. `POST /session` is started on
`session_endpoint_port` whenever `[auth]` is present — mock mode included.

## Deployment artifacts（仅旧版 Rust 实现）

- [`Dockerfile`](Dockerfile) — multi-stage build, unprivileged runtime user
- [`docker-compose.yml`](docker-compose.yml) — example with certbot cert mounts
- [`deploy/cardmind-relay.service`](deploy/cardmind-relay.service) — hardened
  systemd unit (CAP_NET_BIND_SERVICE, no root, read-only everything)

## Development（仅旧版 Rust 实现；Go 新版构建与测试见 docs/go-relay.md 与 docs/go-relay-plan.md）

```bash
cargo test          # unit + integration + end-to-end tests
cargo fmt --check
```

End-to-end coverage includes two real iroh endpoints exchanging encrypted
traffic through an in-process relay instance (including auth
admission/revocation scenarios); see `tests/e2e.rs`.

## What this relay deliberately does not do

- No store-and-forward, no mailbox, no message retention — sync requires
  both devices online simultaneously, by design.
- No per-user traffic accounting. Byte counters exist only as aggregate
  process-wide metrics.
- No content inspection capability — there is nothing to inspect but TLS
  ciphertext it cannot decrypt.

## License

Dual-licensed under [MIT](LICENSE-MIT) OR [Apache-2.0](LICENSE-APACHE), at
your option.
