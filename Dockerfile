# cardmind-relay — multi-stage build
#
# Build:  docker build -t cardmind-relay .
# Run:    see docker-compose.yml or docs/self-host.md

# ---------------------------------------------------------------------------
FROM rust:1.91-bookworm AS builder

WORKDIR /build

# Cache dependencies separately from source.
COPY Cargo.toml Cargo.lock ./
RUN mkdir src && echo 'fn main() {}' > src/main.rs && touch src/lib.rs \
    && cargo build --release --locked \
    && rm -rf src

COPY src ./src
RUN touch src/main.rs src/lib.rs && cargo build --release --locked \
    && strip target/release/cardmind-relay || true

# ---------------------------------------------------------------------------
FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --no-create-home --shell /usr/sbin/nologin relay

COPY --from=builder /build/target/release/cardmind-relay /usr/local/bin/cardmind-relay

USER relay
EXPOSE 80 443 7842/udp 9090

# The relay stores nothing. Mount your config at /etc/cardmind-relay/relay.toml
# and (manual TLS) your certificates read-only.
ENTRYPOINT ["cardmind-relay"]
CMD ["--config", "/etc/cardmind-relay/relay.toml"]
