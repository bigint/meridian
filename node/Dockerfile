# syntax=docker/dockerfile:1
# check=error=true

# The meridian-node and meridian-builder images, one target each. Build them
# from the repository root, which holds the Cargo workspace:
#
#   docker build -f node/Dockerfile --target node .
#   docker build -f node/Dockerfile --target builder .
#
# The binaries are cross-compiled to static musl on the build machine's own
# platform with cargo-zigbuild, so a multi-platform build needs no emulation.

FROM --platform=$BUILDPLATFORM ghcr.io/rust-cross/cargo-zigbuild:0.24.1@sha256:3abe26afb5537ea225c223c6790c1bf056271ef51ea52d2c4e343c569c8f129a AS chef
RUN cargo install --locked cargo-chef@0.1.78
WORKDIR /src

# The dependency recipe changes only when a manifest does, so the
# dependencies' build below stays cached across code changes.
FROM chef AS plan
COPY . .
RUN cargo chef prepare --recipe-path recipe.json

FROM chef AS build
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      arm64) echo aarch64-unknown-linux-musl ;; \
      *) echo x86_64-unknown-linux-musl ;; \
    esac > /triple
# The toolchain rust-toolchain.toml pins, with the target's standard library.
COPY rust-toolchain.toml ./
RUN rustup toolchain install && rustup target add "$(cat /triple)"
COPY --from=plan /src/recipe.json ./
RUN cargo chef cook --release --locked --zigbuild --target "$(cat /triple)" -p meridian-node --recipe-path recipe.json
COPY . .
# Only the last step sees the version, so a release reuses the cached
# dependency build.
ARG VERSION=dev
# The target directory goes in the same step: this layer changes with every
# commit, so caching the build output in it would only cost upload time.
RUN MERIDIAN_VERSION="$VERSION" cargo zigbuild --release --locked --target "$(cat /triple)" -p meridian-node \
 && cp "target/$(cat /triple)/release/meridian-node" /meridian-node \
 && cp "target/$(cat /triple)/release/meridian-builder" /meridian-builder \
 && rm -rf target

# meridian-builder drives BuildKit with buildctl and plans images with
# Railpack. install.sh runs buildkitd from the same image; bin/ci checks they
# agree, and that Railpack's version matches its frontend's.
FROM moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c AS buildkit

# Only downloads the binary for the target, so it runs on the build machine's
# own platform.
FROM --platform=$BUILDPLATFORM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS railpack
ARG RAILPACK_VERSION=0.45.0
ARG RAILPACK_SHA256_AMD64=532518acd96b20b2589c91f64e55864a2db1920731b92baa78db3f23e5055fa2
ARG RAILPACK_SHA256_ARM64=83648f113ad80d698c2074adbd3bc1766e5482f1a0ce95bb9b0ea5a54d56aa4d
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && \
    case "$TARGETARCH" in \
      arm64) arch=arm64 sum="$RAILPACK_SHA256_ARM64" ;; \
      *) arch=x86_64 sum="$RAILPACK_SHA256_AMD64" ;; \
    esac && \
    curl -fsSL -o /tmp/railpack.tar.gz "https://github.com/railwayapp/railpack/releases/download/v${RAILPACK_VERSION}/railpack-v${RAILPACK_VERSION}-${arch}-unknown-linux-musl.tar.gz" && \
    echo "$sum  /tmp/railpack.tar.gz" | sha256sum -c - && \
    tar -xzf /tmp/railpack.tar.gz -C /usr/local/bin railpack

# tini is PID 1: it reaps what a killed build step's children leave behind.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS builder
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini && rm -rf /var/lib/apt/lists/*
COPY --from=buildkit /usr/bin/buildctl /usr/local/bin/buildctl
COPY --from=railpack /usr/local/bin/railpack /usr/local/bin/railpack
COPY --from=build /meridian-builder /usr/local/bin/meridian-builder
# A panic prints where it happened; errors don't pay for a backtrace.
ENV RUST_BACKTRACE=1 \
    RUST_LIB_BACKTRACE=0
ENTRYPOINT ["/usr/bin/tini", "--", "meridian-builder"]
CMD ["run"]

# meridian-node sets up the mesh's firewall rules with iptables. Last, so a
# build without --target makes this one.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS node
RUN apt-get update && apt-get install -y --no-install-recommends iptables ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /meridian-node /usr/local/bin/meridian-node
ENV RUST_BACKTRACE=1 \
    RUST_LIB_BACKTRACE=0
ENTRYPOINT ["meridian-node"]
CMD ["run"]
