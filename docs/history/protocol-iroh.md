# cardmind-relay protocol — client ↔ relay ↔ licensing-service

> **历史文档，仅记录已结束的 Rust/iroh 阶段，不再适用。** 当前 Go 契约见
> [`docs/protocol.md`](../protocol.md)，项目入口见 [`README.md`](../../README.md)。

以下是历史协议原文：

> Status: implemented contract, verified end-to-end against a live
> licensing-service instance. The responsibility split is deliberate: **the
> relay mints its own session tokens**; licensing-service only verifies
> licenses (`verify_license`) and serves the revocation list (`revocations`).
> The relay implements against licensing-service `docs/api.md` (developed in
> `alexcdever/licensing-service`); where the two diverge, the api.md shapes
> win. Every licensing-service call carries `Authorization: Bearer <key>`
> with a verification-tier key — the global relay key or the project's
> verify key, per licensing-service `docs/api.md`.

## 0. Threat model in one paragraph

The relay is a **mere conduit**. All payload traffic is iroh QUIC/TLS
ciphertext, end-to-end encrypted between the two user devices. The relay
cannot decrypt it, does not inspect envelopes, and stores nothing. The only
plaintext artifacts that exist at the relay are:

1. the **auth token** the client presents when connecting, and
2. **connection metadata**: endpoint id (public key), connect/disconnect
   times, aggregate byte counters.

Tokens are never logged. Endpoint ids are logged in redacted short form.

## 1. Transport

The relay speaks the stock [iroh relay
protocol](https://github.com/n0-computer/iroh) (v1.4.x line), unchanged:

| Endpoint | Purpose |
|---|---|
| `HTTPS /relay` | WebSocket upgrade, main relay channel |
| `HTTP(S) /ping` | latency probe (net_report) |
| `HTTP /generate_204` | captive portal probe |
| `UDP <quic.bind_addr>` (optional; commonly `:7842`) | QUIC address discovery (QAD) |

CardMind clients point at the relay with a relay URL, e.g.
`https://relay.example.com` (see README § client integration).

## 2. Authentication modes

| Mode | Config | Behavior |
|---|---|---|
| **anonymous** | no `[auth]` section | everyone admitted — third-party/self-host default |
| **enforced** | `[auth]` with `auth_service_url` | token required; verified as below |
| **mock** | `[auth]` without `auth_service_url` | any non-empty token admitted — development only, never expose publicly |

In enforced mode the client presents its token either as an
`Authorization: Bearer <token>` header (native clients) or a `?token=`
query parameter (browser/Wasm clients). Both are standard iroh-relay
conveyances (`RelayConfig::with_auth_token` in iroh ≥ 1.4).

## 3. Token types

### 3.1 License (issued by licensing-service)

HS256 JWT signed with the project's secret — licensing-service is its sole
issuer; the relay never validates this signature itself, it delegates to
`verify_license`. Claims (matching licensing-service `LicenseClaims`):

```json
{
  "sub": "<subscription-id>",
  "pid": "<project-id>",
  "kind": "<plan-code, e.g. purchase>",
  "dl": 5,
  "iat": 1765000000,
  "exp": 1767600000   // omitted for permanent licenses
}
```

### 3.2 Relay session token (used for connections)

HS256 JWT **minted by the relay itself** with its own private session
signing key (`auth.session_signing_key`). licensing-service never sees
these tokens and has no minting authority over the relay — the key is the
relay's alone, which is exactly what makes local verification sound.
Claims:

```json
{
  "sub": "<subscription-id>",
  "dev": "<device-id>",
  "iat": 1765000000,
  "exp": 1767600000
}
```

`sub` is the subscription id exactly as licensing-service's
`verify_license` reported it — that is the link the revocation blacklist
matches against.

Validity: **30 days** from issuance, fixed by the relay.

> Design note: the session token is the relay's **own connection
> credential**, so the relay is its sole issuer. licensing-service's job
> ends at attesting license validity (`verify_license`) and publishing
> revocations. Because the signing key never leaves the relay, there is no
> shared-secret surface at all: a compromised licensing-service cannot mint
> relay sessions, and the relay operator rotating the key invalidates all
> sessions at once — the only "key distribution" there is.

## 4. First connection: license → session token

```text
client                relay                    licensing-service
  │                     │                          │
  │  POST /session      │                          │
  │  {license,          │                          │
  │   device_id}        │                          │
  │────────────────────▶│  POST /projects/:id/     │
  │                     │      verify_license      │
  │                     │  Authorization: Bearer   │
  │                     │    <relay/verify key>    │
  │                     │  {license, device_id}    │
  │                     │─────────────────────────▶│
  │                     │  200 {valid:true,        │
  │                     │   kind, subscription_id, │
  │                     │   expires_at}            │
  │                     │◀─────────────────────────│
  │                     │                          │
  │                     │  signs session token     │
  │                     │  LOCALLY with its own    │
  │                     │  key (sub, dev, iat,     │
  │                     │  exp = now + 30d)        │
  │  200 {valid:true,   │                          │
  │   session_token,    │                          │
  │   subscription_id,  │                          │
  │   expires_at}       │                          │
  │◀────────────────────│                          │
```

The request body is JSON. `license` is the field clients send; the legacy
spelling `token` is still accepted for one release cycle and is used when
`license` is absent or blank. `device_id` is optional — when it is missing or
blank the relay forwards no `device_id` to licensing-service.

Error responses of the relay's `/session` endpoint:

| HTTP | body `reason` | Meaning |
|---|---|---|
| 400 | `missing license` | no `license` (or legacy `token`) in the request; licensing-service is not called |
| 401 | licensing-service's `reason` verbatim (`license is not valid` when it gives none), or `license revoked; renew your license` | license invalid, or the subscription is already on the relay's revocation blacklist |
| 503 | `authentication service temporarily unavailable; retry later` | licensing-service unreachable, answered a non-2xx status, returned an unparseable body, or answered `valid: true` without `subscription_id` |

The relay refuses to mint a session for a subscription already on its
revocation blacklist — a revoked subscription cannot re-enter through
issuance.

In mock mode `/session` still requires a non-empty `license` (400 otherwise)
and answers `{"valid": true, "session_token": "mock-session-token",
"subscription_id": "mock-subscription", "expires_at": <now + 30 days>}` so
local client development can exercise the flow without any licensing-service.

The endpoint listens on `0.0.0.0:<session_endpoint_port>` (default port
3341), including in enforced mode; it is not restricted to loopback. It serves
plain HTTP, so deployments must restrict network access or terminate TLS in
front of it. A license and its returned session token must not traverse an
untrusted network in cleartext.

Every licensing-service call carries `Authorization: Bearer
<auth_service_api_key>` and uses a 10-second HTTP timeout. An HTTPS
`auth_service_url` is verified against the webpki public root store — there is
no option for a private CA, so an HTTPS licensing-service needs a publicly
trusted certificate.

Renewal: there is no refresh endpoint anywhere — when a session nears
expiry the client simply re-runs `POST /session` with its license, which is
idempotent and equivalent. The license's device limit is enforced by
licensing-service at this point: the forwarded `device_id` registers the
device (re-registration of the same device is a no-op).

The client then uses the **session token** for all relay connections.

## 5. Connecting to the relay

```text
client: CONNECT wss://relay.example.com/relay
        Authorization: Bearer <session-token>
```

Relay decision procedure (enforced mode):

1. No token → **deny** `authentication required…`
2. Token verifies as a session token against the relay's own signing key:
   - `exp` passed → deny `session token expired; renew it via POST /session`
   - `sub` in revocation blacklist → deny `subscription revoked…`
   - otherwise **admit** — *no licensing-service call happens*
3. Otherwise treated as a license presented directly (off the normal path —
   the client should have exchanged it at `/session`); no `device_id` is
   forwarded on this path, because the relay has no device identity at
   connect time:
   - `POST verify_license` → invalid → deny `token is not a valid relay
     session`, or `license revoked; renew your license` when
     licensing-service's reason is `revoked` (other reasons are not passed
     through at connect time)
   - valid + not expired + not revoked → **admit** (helps recovery; the
     client should still fetch a session token to stop paying this round
     trip on every connect)
   - licensing-service unreachable → deny `authentication service
     temporarily unavailable` (**fail closed**)

Note step 2 is self-contained by construction: any token that verifies
against the relay's private key was necessarily minted by this relay, so
there is no project/kind confusion to check for.

Denials carry a human-readable reason in the relay handshake close, surfaced
to the user by the client (iroh exposes it as `auth_denied_reason`).

## 6. Revocation sync

```text
every auth.revocation_poll_secs (default 60s):
  GET <auth_service_url>/projects/:id/revocations?since=<watermark>
  → { "revoked_subscription_ids": ["…", "…"], "since": 0, "server_time": 1765500000 }
```

- licensing-service answers a **complete revocation snapshot** regardless
  of `since` (the earlier incremental scheme had a same-second watermark
  gap); applying it is an idempotent union into the relay's in-memory
  blacklist, so a delayed or failed poll never loses a revocation.
- An initial sync runs **before the first admission decision** at startup;
  without it a freshly restarted relay would admit revoked licenses for a
  whole poll interval. Its failure is non-fatal (fail-open only in the sense
  that the relay still serves already-verified session holders while
  licensing-service is down).
- Sync failures are logged and retried next interval; the relay never wipes
  or downgrades its list on errors.
- Revocations are enforced at **connect time**. Sessions already established
  are not torn down mid-connection in the MVP (documented limitation; the
  window is bounded by client reconnect behavior).
- Restart = empty list = re-fetch the complete snapshot. Nothing is
  persisted. Session tokens are stateless and stay valid across relay
  restarts as long as `session_signing_key` is unchanged; a restart only
  empties the blacklist.

## 7. What the relay logs

```text
INFO relay connection admitted  peer=1a2b3c4d… mode=session
INFO relay connection closed    peer=1a2b3c4d… duration_secs=371
INFO relay connection denied    peer=1a2b3c4d… reason="session token expired…"
```

- endpoint ids redacted to 8 characters
- `mode` is `session` (session token verified locally), `subscription`
  (license verified through licensing-service at connect time) or `mock`
- tokens **never** appear in logs at any level
- byte counts exist only as aggregate metrics (iroh relay protocol counters),
  not per connection — the relay deliberately keeps no per-user traffic log

## 8. Error reasons (client-facing)

| reason string prefix | meaning | client action |
|---|---|---|
| `authentication required` | no token presented | obtain session token first |
| `session token expired` | 30-day session over | `POST /session` with the license |
| `license expired` | license (presented directly) lapsed | renew |
| `subscription revoked` | session valid but subscription revoked | renew / contact support |
| `license revoked` | license (presented directly) revoked by operator | renew / contact support |
| `token is not a valid relay session` | bad/expired token | re-login / re-run `POST /session` |
| `authentication service temporarily unavailable` | relay can't reach licensing-service | retry later |
