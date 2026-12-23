# syntax=docker/dockerfile:1

# ---------- Build stage ----------
FROM golang:1.23-bookworm AS build

WORKDIR /src

# Cache module downloads separately from source changes.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" -o /out/rani ./cmd/rani \
 && go build -trimpath -ldflags="-s -w" -o /out/ranictl ./cmd/ranictl

# ---------- Runtime stage ----------
FROM debian:bookworm-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates tzdata \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --gid 10001 rani \
 && useradd --uid 10001 --gid 10001 --no-create-home --home-dir /app --shell /usr/sbin/nologin rani \
 && mkdir -p /app /data \
 && chown -R 10001:10001 /app /data

WORKDIR /app

COPY --from=build /out/rani /app/rani
COPY --from=build /out/ranictl /app/ranictl
# Templates and static assets (RANI_STATIC_DIR=web/static, RANI_TEMPLATES_DIR=web/templates).
COPY --from=build --chown=10001:10001 /src/web /app/web

ENV TZ=Africa/Casablanca \
    RANI_ENV=production \
    RANI_LISTEN_ADDR=:8080 \
    RANI_DATA_DIR=/data \
    RANI_STATIC_DIR=web/static \
    RANI_TEMPLATES_DIR=web/templates

USER 10001:10001

VOLUME ["/data"]
EXPOSE 8080

# No curl/wget in the slim image: the binary probes its own /healthz endpoint.
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD ["/app/rani", "-healthcheck"]

ENTRYPOINT ["/app/rani"]
