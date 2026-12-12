# cardmind-relay protocol — client ↔ relay ↔ auth-service

> Status: MVP contract. The auth-service API is developed in parallel; this
> document is the frozen interface the relay implements against. Any mismatch
> discovered when auth-service stabilizes is resolved by adapting the relay
(this file is authoritative for what the relay does today).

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

HS256 JWT signed with the **same project secret** the relay is configured
with. Claims (matching auth-service `SessionClaims`):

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

Default validity: **30 days** (`auth.session_ttl_secs`).

> Design note: the design doc says the relay "issues its own session token".
> Because HS256 is symmetric, the relay and auth-service share the same
> signing capability; the MVP therefore mints session tokens in the relay's
> own `/session` endpoint after verifying the subscription token against
> auth-service. Functionally this is identical to auth-service minting them,
with one less round trip. If auth-service later mints them directly,
nothing in this file changes except the issuer — verification is the same.

## 4. First connection: subscription token → session token

```
client                relay                    auth-service
  │                     │                          │
  │  POST /session      │                          │
  │  {token, device_id} │                          │
  │────────────────────▶│  POST /projects/:id/verify_token
  │                     │  {token, kind:"relay"}   │
  │                     │─────────────────────────▶│
  │                     │  {valid:true, kind,      │
  │                     │   expires_at,            │
  │                     │   subscription_id}       │
  │                     │◀─────────────────────────│
  │                     │ (check revocation list)  │
  │  200 {session_token,│                          │
  │       expires_at}   │                          │
  │◀────────────────────│                          │
```

Error responses of `POST /session`:

| HTTP | Meaning |
|---|---|
| 401 | token missing/invalid/expired/revoked — body carries the reason |
| 400 | a session token was presented instead of a subscription token |
| 502-ish (401 with "unavailable") | auth-service unreachable — retry later |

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
3. Otherwise treated as a subscription token:
   - `sub` already in revocation list → deny (cheap local check)
   - `POST verify_token` → invalid → deny `subscription token is not valid`
   - valid + not expired + not revoked → **admit**
   - auth-service unreachable → deny `authentication service temporarily
     unavailable` (**fail closed**)

Denials carry a human-readable reason in the relay handshake close, surfaced
to the user by the client (iroh exposes it as `auth_denied_reason`).

## 6. Revocation sync

```
every auth.revocation_poll_secs (default 60s):
  GET <auth_service_url>/projects/:id/revocations?since=<watermark>
  → { "revocations": [ {"subscription_id": "...", "revoked_at": 1765000000} ] }
```

- The relay keeps an in-memory revocation set plus a `since` watermark that
  only advances when entries are applied.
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
| `subscription token is not valid` | bad token | re-login / re-purchase flow |
| `authentication service temporarily unavailable` | relay can't reach auth-service | retry later |
