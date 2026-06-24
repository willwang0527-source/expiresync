# ── Stage 1: build ────────────────────────────────────────────────────────────
FROM golang:1.21-alpine AS builder

# Install build dependencies for CGO-free SQLite (modernc.org/sqlite is pure Go)
RUN apk add --no-cache git ca-certificates tzdata

WORKDIR /src

# Cache dependency download layer separately from source compilation.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Build a fully static binary (no CGO required for modernc.org/sqlite).
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build -trimpath -ldflags="-s -w" \
    -o /out/expiresync ./cmd/expiresync

# ── Stage 2: runtime ──────────────────────────────────────────────────────────
FROM alpine:3.20

# ca-certificates for TLS to TOS; tzdata for correct log timestamps.
RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -S vepfs && adduser -S -G vepfs vepfs

COPY --from=builder /out/expiresync /usr/local/bin/expiresync

# Default directories (override via volume mounts).
RUN mkdir -p /config /data && chown -R vepfs:vepfs /config /data

USER vepfs

ENTRYPOINT ["/usr/local/bin/expiresync"]
CMD ["-config", "/config/config.yaml"]
