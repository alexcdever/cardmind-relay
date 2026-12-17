# Self-hosting cardmind-relay

This guide takes a fresh Linux VPS to a running relay in about 15 minutes.
The relay stores nothing and cannot read user traffic; running it is cheap —
a 1-core/512 MB instance handles a personal sync network easily.

## 1. Requirements

- A Linux server with a public IP (x86_64 or arm64)
- A domain name pointing at it, e.g. `relay.example.com` (required for TLS)
- Open ports: **80/tcp, 443/tcp, 7842/udp**

## 2. Install

### Option A: prebuilt binary / cargo

```bash
cargo install --git https://github.com/alexcdever/cardmind-relay cardmind-relay
# or copy a release binary to /usr/local/bin/cardmind-relay
```

Building from source needs Rust 1.91 or newer (`rust-version = "1.91"` in
`Cargo.toml`).

### Option B: Docker

```bash
git clone https://github.com/alexcdever/cardmind-relay
cd cardmind-relay
# edit config/relay.example.toml first (step 4), then:
docker compose up -d --build
```

## 3. Create the service user and directories (binary install)

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin cardmind-relay
sudo mkdir -p /etc/cardmind-relay/certs
```

## 4. Certificates

### Option A: certbot + manual mode (recommended)

```bash
sudo apt install certbot     # or your distro's package
sudo certbot certonly --standalone -d relay.example.com
```

Port 80 must be free during issuance. Then make the certificates readable
by the relay — copy them with a deploy hook (never run the relay as root):

```bash
sudo tee /etc/letsencrypt/renewal-hooks/deploy/cardmind-relay.sh <<'EOF'
#!/bin/sh
cp /etc/letsencrypt/live/relay.example.com/fullchain.pem /etc/cardmind-relay/certs/
cp /etc/letsencrypt/live/relay.example.com/privkey.pem   /etc/cardmind-relay/certs/
chown cardmind-relay:cardmind-relay /etc/cardmind-relay/certs/*.pem
chmod 640 /etc/cardmind-relay/certs/*.pem
EOF
sudo chmod +x /etc/letsencrypt/renewal-hooks/deploy/cardmind-relay.sh
sudo /etc/letsencrypt/renewal-hooks/deploy/cardmind-relay.sh   # run once now
```

The relay re-reads the certificate files every 24 hours, so renewals need
**no restart and no reload**.

### Option B: built-in Let's Encrypt mode

In `relay.toml` use `mode = "letsencrypt"` with `hostnames`, `contact` and
`acme_cache_dir`. The relay talks to the ACME server itself; port 80 must be
reachable for the http-01 challenge. Test with `acme_staging = true` first.

### Option C: no TLS — local testing only

Omit the `[tls]` section entirely. Every relay service is then served
plaintext on `http_bind_addr`. Do not expose this on the internet; iroh
clients also refuse plain-HTTP relay URLs by default outside development.

## 5. Configure

```bash
sudo cp config/relay.example.toml /etc/cardmind-relay/relay.toml
sudo editor /etc/cardmind-relay/relay.toml
```

Minimal anonymous relay (the right choice for self-hosting):

```toml
http_bind_addr = "[::]:80"

[tls]
https_bind_addr = "[::]:443"
mode = "manual"
cert_path = "/etc/cardmind-relay/certs/fullchain.pem"
key_path  = "/etc/cardmind-relay/certs/privkey.pem"

[quic]
bind_addr = "[::]:7842"
```

Validate before starting — the relay refuses to boot on any inconsistency:

```bash
cardmind-relay --config /etc/cardmind-relay/relay.toml --check
```

It prints `configuration OK: <path>` and exits 0. On any problem it lists
every problem found and exits with code 2, without starting the server.

## 6. Run

```bash
sudo cp deploy/cardmind-relay.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now cardmind-relay
journalctl -u cardmind-relay -f
```

## 7. Verify

```bash
# captive portal probe (plain HTTP):
curl -i http://relay.example.com/generate_204        # expect 204

# HTTPS endpoint alive:
curl -i https://relay.example.com/generate_204       # expect 204

# relay endpoint exists (expects a websocket upgrade, so 4xx is fine,
# a TLS handshake completing at all is the real check):
curl -i https://relay.example.com/relay
```

Then configure the CardMind client with relay URL `https://relay.example.com`
and confirm two devices sync across networks. If you are testing without a
public hostname, see the plaintext notes above.

## 8. Firewall checklist

| port | proto | why |
|---|---|---|
| 80/tcp | TCP | captive probe (+ ACME challenge) |
| 443/tcp | TCP | HTTPS relay endpoint |
| 7842/udp | UDP | QUIC address discovery (optional but recommended) |

## 9. Operations notes

- **Logs**: `journalctl -u cardmind-relay`. Only connection metadata is
  logged: redacted endpoint ids, durations. No tokens, no content (there is
  no plaintext content at this layer, by design).
- **Metrics**: set `metrics_bind_addr` and scrape the standard iroh relay
  counters (aggregate bytes/packets, connection counts).
- **Storage**: none. There is no data directory, no database, nothing to
  back up. The only state is your config and certificates.
- **Upgrades**: replace the binary / rebuild the container and restart.
  Zero state migration, ever.
