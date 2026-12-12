# cardmind-relay protocol — client ↔ relay ↔ auth-service

> Status: MVP contract. The relay implements against auth-service
> `docs/api.md` (developed in parallel in `alexcdever/auth-service`); where
> the two diverge, the api.md shapes win — specifically the `relay_session`
> issuance endpoint and the `revocations` response shape.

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
| `UDP :7842` | QUIC address discovery (QAD) |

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

### 3.1 Subscription token (issued by auth-service)

HS256 JWT. Claims (matching auth-service `TokenClaims`):

```json
{
  "sub": "<subscription-id>",
  "pid": "<project-id>",
  "kind": "relay",
  "dl": 5,
  "iat": 1765000000,
  "exp": 1767600000
}
```

### 3.2 Relay session token (used for connections)

HS256 JWT **issued by auth-service** (`POST /projects/:id/relay_session`)
with the project's HS256 secret — the same secret the relay is configured
with, so the relay can verify it locally without any callback. Claims
(matching auth-service `SessionClaims`):

```json
{
  "sub": "<subscription-id>",
  "pid": "<project-id>",
  "dev": "<device-id>",
  "kind": "session",
  "iat": 1765000000,
  "exp": 1767600000
}
```

Default validity: **30 days**, set by auth-service.

> Design note: auth-service is the **single issuer** of session tokens
> (`POST /projects/:id/relay_session`). Because HS256 is symmetric, the
> official relay shares the signing secret and therefore verifies session
> tokens purely locally — it never mints anything itself. The relay's own
> `POST /session` endpoint is a thin proxy so clients only ever need to
> reach the relay's public address; auth-service stays on loopback.

## 4. First connection: subscription token → session token

```
client                relay                    auth-service
  │                     │                          │
  │  POST /session      │                          │
  │  {token, device_id} │                          │
  │────────────────────▶│  POST /projects/:id/     │
  │                     │      relay_session       │
  │                     │  {relay_token, device_id}│
  │                     │─────────────────────────▶│
  │                     │  {valid:true,            │
  │                     │   session_token,         │
  │                     │   subscription_id,       │
  │                     │   expires_at}            │
  │                     │◀─────────────────────────│
  │  200 (response      │                          │
  │   passed through)   │                          │
  │◀────────────────────│                          │
```

The relay's `/session` endpoint passes the auth-service response through
verbatim. Error responses:

| HTTP | Meaning |
|---|---|
| 401 | subscription token invalid/expired/revoked — `reason` in body |
| 400 | token field missing in the request |
| 503 | auth-service unreachable — retry later |

In mock mode `/session` answers a synthetic `mock-session-token` so local
client development can exercise the flow without any auth-service.

Renewal: auth-service also offers `POST /projects/:id/relay_session/refresh`
(session token may be expired, relay token must still be valid). The MVP
relay does not proxy refresh — clients can simply re-run `POST /session`
with their subscription token, which is equivalent.

The client then uses the **session token** for all relay connections.

## 5. Connecting to the relay

```
client: CONNECT wss://relay.example.com/relay
        Authorization: Bearer <session-token>
```

Relay decision procedure (enforced mode):

1. No token → **deny** `authentication required…`
2. Token decodes as a valid HS256 session token:
   - wrong `pid` → deny `session token belongs to a different project`
   - `exp` passed → deny `session token expired; renew it via /session`
   - `sub` in revocation list → deny `subscription revoked…`
   - otherwise **admit** — *no auth-service call happens*
3. Otherwise treated as a subscription token presented directly (off the
   normal path — the client should have exchanged it at `/session`):
   - `POST verify_token` → invalid → deny `token is not a valid relay session`
     (or the auth-service reason, e.g. `subscription revoked`)
   - valid + not expired + not revoked → **admit** (helps recovery; the
     client should still fetch a session token to stop paying this round
     trip on every connect)
   - auth-service unreachable → deny `authentication service temporarily
     unavailable` (**fail closed**)

Denials carry a human-readable reason in the relay handshake close, surfaced
to the user by the client (iroh exposes it as `auth_denied_reason`).

## 6. Revocation sync

```
every auth.revocation_poll_secs (default 60s):
  GET <auth_service_url>/projects/:id/revocations?since=<watermark>
  → { "revoked_subscription_ids": ["…", "…"], "since": 0, "server_time": 1765500000 }
```

- The relay keeps an in-memory revocation set. The watermark is the
  `server_time` of the last successfully applied response — exactly what the
  auth-service API prescribes — and it advances even on empty responses.
- Sync failures are logged and retried next interval; the relay never wipes
  or downgrades its list on errors.
- Revocations are enforced at **connect time**. Sessions already established
  are not torn down mid-connection in the MVP (documented limitation; the
  window is bounded by client reconnect behavior).
- Restart = empty list = re-fetch from `since=0`. Nothing is persisted.

## 7. What the relay logs

```
INFO relay connection admitted  peer=1a2b3c4d… mode=session
INFO relay connection closed    peer=1a2b3c4d… duration_secs=371
INFO relay connection denied    peer=1a2b3c4d… reason="session token expired…"
```

- endpoint ids redacted to 8 characters
- tokens **never** appear in logs at any level
- byte counts exist only as aggregate metrics (iroh relay protocol counters),
  not per connection — the relay deliberately keeps no per-user traffic log

## 8. Error reasons (client-facing)

| reason string prefix | meaning | client action |
|---|---|---|
| `authentication required` | no token presented | obtain session token first |
| `session token expired` | 30-day session over | `POST /session` with subscription token |
| `session token belongs to a different project` | wrong relay/project pairing | fix configuration |
| `token kind is not a relay session` | purchase token misused as session | use correct token |
| `subscription expired` | subscription lapsed | renew |
| `subscription revoked` | revoked by operator | renew / contact support |
| `token is not a valid relay session` | bad/expired token | re-login / re-run `POST /session` |
| `authentication service temporarily unavailable` | relay can't reach auth-service | retry later |
