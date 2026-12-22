# Tessera relayer: a static binary on a minimal Alpine base, no Go toolchain at runtime.
#
#   docker build -t tessera-relayer relayer/
#   docker run --env-file relayer.env \
#     -e TESSERA_DEPLOYMENTS_DIR=/etc/tessera/deployments -e TESSERA_HTTP_ADDR=0.0.0.0:9090 \
#     -v "$PWD/deployments:/etc/tessera/deployments:ro" -p 127.0.0.1:9090:9090 \
#     tessera-relayer run --roles watcher,executor
#
# Configuration comes from the environment (see docs/07-developer-guide.mdx); keys and
# endpoints are never baked into the image. The two -e flags override a relayer.env written
# for running the binary directly. With no arguments it prints its help: roles are always
# the operator's explicit choice.

FROM golang:1.26-alpine AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=2.0.0-dev
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w -X github.com/tessera-bridge/tessera/internal/cli.Version=${VERSION}" \
    -o /tessera \
    ./cmd/tessera

# ─── Runtime ──────────────────────────────────────────────────────────────────

FROM alpine:3.22

# TLS roots for https endpoints, from the builder image's bundle: the binary needs nothing
# else from the OS (it loads no time zones), so the runtime stage installs no packages.
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=builder /tessera /usr/local/bin/tessera

# Paths inside the image, not deployment values: the manifest is mounted at this directory,
# and the health listener binds every interface of the container so a published port (or
# the orchestrator's probe) can reach it. Override either with -e.
ENV TESSERA_DEPLOYMENTS_DIR=/etc/tessera/deployments \
    TESSERA_HTTP_ADDR=0.0.0.0:9090

USER 10001:10001

# /healthz, /readyz and /metrics. Publish it privately (127.0.0.1) or keep it in-cluster.
EXPOSE 9090

HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --retries=3 \
    CMD ["/bin/sh", "-c", "wget -q -O /dev/null \"http://127.0.0.1:${TESSERA_HTTP_ADDR##*:}/healthz\" || exit 1"]

ENTRYPOINT ["/usr/local/bin/tessera"]
CMD ["--help"]
