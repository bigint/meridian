# Kaji's image, for both `kaji node` and `kaji build`. Build it from the
# repository root, which holds the Cargo workspace:
#
#   docker build -f kaji/Dockerfile .
#
# The binary is cross-compiled to static musl on the build machine's own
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
ARG VERSION=dev
RUN case "$TARGETARCH" in \
      arm64) echo aarch64-unknown-linux-musl ;; \
      *) echo x86_64-unknown-linux-musl ;; \
    esac > /triple
# The toolchain rust-toolchain.toml pins, with the target's standard library.
COPY rust-toolchain.toml ./
RUN rustup toolchain install && rustup target add "$(cat /triple)"
COPY --from=plan /src/recipe.json ./
RUN cargo chef cook --release --zigbuild --target "$(cat /triple)" -p kaji --recipe-path recipe.json
COPY . .
RUN MERIDIAN_VERSION="$VERSION" cargo zigbuild --release --locked --target "$(cat /triple)" -p kaji \
 && cp "target/$(cat /triple)/release/kaji" /kaji

# kaji build drives BuildKit with buildctl and plans images with Railpack.
FROM moby/buildkit:v0.35.1 AS buildkit

FROM debian:13-slim AS railpack
ARG RAILPACK_VERSION=0.45.0
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && \
    case "$TARGETARCH" in arm64) arch=arm64 ;; *) arch=x86_64 ;; esac && \
    curl -fsSL "https://github.com/railwayapp/railpack/releases/download/v${RAILPACK_VERSION}/railpack-v${RAILPACK_VERSION}-${arch}-unknown-linux-musl.tar.gz" | tar -xz -C /usr/local/bin railpack

# kaji node sets up the mesh's firewall rules with iptables.
FROM debian:13-slim
RUN apt-get update && apt-get install -y --no-install-recommends iptables ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=buildkit /usr/bin/buildctl /usr/local/bin/buildctl
COPY --from=railpack /usr/local/bin/railpack /usr/local/bin/railpack
COPY --from=build /kaji /usr/local/bin/kaji
ENTRYPOINT ["kaji"]
CMD ["node"]
