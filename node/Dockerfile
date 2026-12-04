# The meridian-node and meridian-builder images, one target each. Build them
# from the repository root, which holds the Cargo workspace:
#
#   docker build -f node/Dockerfile --target node .
#   docker build -f node/Dockerfile --target builder .
#
# The binaries are cross-compiled to static musl on the build machine's own
# platform with cargo-zigbuild, so a multi-platform build needs no emulation.

FROM --platform=$BUILDPLATFORM ghcr.io/rust-cross/cargo-zigbuild:0.24.1 AS chef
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
RUN cargo chef cook --release --zigbuild --target "$(cat /triple)" -p meridian-node --recipe-path recipe.json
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

# meridian-builder drives BuildKit with buildctl and plans images with Railpack.
FROM moby/buildkit:v0.35.1 AS buildkit

FROM debian:12-slim AS railpack
ARG RAILPACK_VERSION=0.45.0
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && \
    case "$TARGETARCH" in arm64) arch=arm64 ;; *) arch=x86_64 ;; esac && \
    curl -fsSL "https://github.com/railwayapp/railpack/releases/download/v${RAILPACK_VERSION}/railpack-v${RAILPACK_VERSION}-${arch}-unknown-linux-musl.tar.gz" | tar -xz -C /usr/local/bin railpack

FROM debian:12-slim AS builder
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=buildkit /usr/bin/buildctl /usr/local/bin/buildctl
COPY --from=railpack /usr/local/bin/railpack /usr/local/bin/railpack
COPY --from=build /meridian-builder /usr/local/bin/meridian-builder
ENTRYPOINT ["meridian-builder"]
CMD ["run"]

# meridian-node sets up the mesh's firewall rules with iptables. Last, so a
# build without --target makes this one.
FROM debian:12-slim AS node
RUN apt-get update && apt-get install -y --no-install-recommends iptables ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /meridian-node /usr/local/bin/meridian-node
ENTRYPOINT ["meridian-node"]
CMD ["run"]
