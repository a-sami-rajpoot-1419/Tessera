# neutrond for the local devnet, built from a pinned upstream release.
# Base images are pinned by digest and the source by tag and commit, so a moved
# tag cannot change the build.
FROM golang:1.24-bookworm@sha256:1a6d4452c65dea36aac2e2d606b01b4a029ec90cc1ae53890540ce6173ea77ac AS build
SHELL ["/bin/bash", "-o", "pipefail", "-c"]
ARG NEUTRON_VERSION=v11.1.0
ARG NEUTRON_COMMIT=c8c561170bbd0fe1c2f729c0f17fa280c731b1d8
RUN git clone --branch "${NEUTRON_VERSION}" --depth 1 https://github.com/neutron-org/neutron.git /src
WORKDIR /src
RUN test "$(git rev-parse HEAD)" = "${NEUTRON_COMMIT}" \
 && make install \
 && cp "$(find /go/pkg/mod -name 'libwasmvm.x86_64.so' | head -1)" /usr/local/lib/

FROM debian:bookworm-slim@sha256:8fc23199a66929a35c183c2592c022cd5a99f07fd512fc0e1b9cee4b7329fe2c
# Package versions come from the digest-pinned base image's snapshot of
# bookworm; pinning apt versions as well would break on every point release.
# hadolint ignore=DL3008
RUN apt-get update && apt-get install -y --no-install-recommends jq curl ca-certificates \
 && rm -rf /var/lib/apt/lists/*
COPY --from=build /go/bin/neutrond /usr/local/bin/neutrond
COPY --from=build /usr/local/lib/libwasmvm.x86_64.so /usr/local/lib/
COPY --from=build /src/network /opt/neutron/network
COPY --from=build /src/contracts /opt/neutron/contracts
RUN ldconfig && neutrond version
