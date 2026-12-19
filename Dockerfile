# cardmind-relay — static Go build
#
# Build:  docker build -t cardmind-relay .
# Run:    see docker-compose.yml or docs/self-host.md
#
# The relay only listens on host loopback. The host nginx terminates public
# TLS and proxies exact "/" to 127.0.0.1:3341; the management endpoint stays
# on 127.0.0.1:9092. No public ports are published by this image.

FROM golang:1.26-bookworm AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux \
    go build -mod=readonly -trimpath -ldflags="-s -w" \
    -o /out/cardmind-relay ./cmd/cardmind-relay

FROM debian:bookworm-slim

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd --system --gid 10001 cardmind-relay \
    && useradd --system --uid 10001 --gid cardmind-relay \
         --home-dir /var/lib/cardmind-relay-go --no-create-home \
         --shell /usr/sbin/nologin cardmind-relay \
    && install -d -m 0700 -o cardmind-relay -g cardmind-relay /var/lib/cardmind-relay-go \
    && install -d -m 0750 -o root -g cardmind-relay /etc/cardmind-relay-go

COPY --from=builder /out/cardmind-relay /usr/local/bin/cardmind-relay

USER cardmind-relay

# The strict JSON config and the identity key are mounted by the operator;
# the image contains neither. The relay stores no content and no database.
ENTRYPOINT ["/usr/local/bin/cardmind-relay"]
CMD ["serve", "-config", "/etc/cardmind-relay-go/relay.json"]
