# Tessera relayer: a static binary on a minimal Alpine base, no Go toolchain at runtime.
#
#   docker build -t tessera-relayer relayer/
#   docker run --env-file relayer.env \
#     -e TESSERA_DEPLOYMENTS_DIR=/etc/tessera/deployments -e TESSERA_HTTP_ADDR=0.0.0.0:9090 \
#     -v "$PWD/deployments:/etc/tessera/deployments:ro" -p 127.0.0.1:9090:9090 \
#     tessera-relayer run --roles watcher,executor
#
# Configuration comes from the environment (see docs/run-a-relayer.md); keys and
# endpoints are never baked into the image. The two -e flags override a relayer.env written
# for running the binary directly. With no arguments it prints its help: roles are always
# the operator's explicit choice.

# Compiled on the build machine for the target platform, so an ARM64 server image
# (docker buildx build --platform linux/arm64) needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS builder

ARG TARGETOS TARGETARCH

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=2.0.0-dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath \
    -ldflags="-s -w -X github.com/tessera-bridge/tessera/internal/cli.Version=${VERSION}" \
    -o /tessera \
    ./cmd/tessera

# ─── Attack demonstration ─────────────────────────────────────────────────────
# docker build --target adversary: its own image, so the relayer's never holds attack code.

FROM builder AS adversary-builder
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /tessera-adversary ./cmd/tessera-adversary

FROM alpine:3.22 AS adversary
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=adversary-builder /tessera-adversary /usr/local/bin/tessera-adversary
ENV TESSERA_DEPLOYMENTS_DIR=/etc/tessera/deployments
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/tessera-adversary"]
CMD ["-serve"]

# ─── Runtime ──────────────────────────────────────────────────────────────────

FROM alpine:3.22 AS relayer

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
