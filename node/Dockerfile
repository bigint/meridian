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
# cargo-about lists the licences of the crates a binary links.
RUN cargo install --locked cargo-chef@0.1.78 && \
    cargo install --locked --features cli cargo-about@0.9.3
WORKDIR /src

# The dependency recipe changes only when a manifest does, so the
# dependencies' build below stays cached across code changes.
FROM chef AS plan
COPY . .
RUN cargo chef prepare --recipe-path recipe.json

# The toolchain rust-toolchain.toml pins, with the target's standard
# library: the build and the licences below both start from it.
FROM chef AS toolchain
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      arm64) echo aarch64-unknown-linux-musl ;; \
      *) echo x86_64-unknown-linux-musl ;; \
    esac > /triple
COPY rust-toolchain.toml ./
RUN rustup toolchain install && rustup target add "$(cat /triple)"

FROM toolchain AS build
COPY --from=plan /src/recipe.json ./
RUN cargo chef cook --release --locked --zigbuild --target "$(cat /triple)" -p meridian-node --recipe-path recipe.json
COPY . .
# The version is not compiled in: each image sets it below, so a release
# reuses this build from main's cache. The target directory goes in the
# same step: this layer changes with every commit, so caching the build
# output in it would only cost upload time.
RUN cargo zigbuild --release --locked --target "$(cat /triple)" -p meridian-node \
 && cp "target/$(cat /triple)/release/meridian-node" /meridian-node \
 && cp "target/$(cat /triple)/release/meridian-builder" /meridian-builder \
 && rm -rf target

# The licences of the crates the binaries link, with their texts, which
# their licences ask to travel with them. A stage of its own, so it runs
# beside the build. Every crate is fetched first, so cargo-about reads them
# offline.
FROM toolchain AS licences
COPY . .
RUN cargo fetch --locked \
 && cargo about generate --frozen --fail --target "$(cat /triple)" -m node/Cargo.toml -o /THIRD_PARTY_LICENSES about.hbs

# meridian-builder drives BuildKit with buildctl and plans images with
# Railpack. install.sh runs buildkitd from the same image; bin/ci checks they
# agree, that BuildKit's licence below is that release's, and that
# Railpack's version matches its frontend's.
FROM moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c AS buildkit

# Only downloads the binary for the target, and licences, so it runs on the
# build machine's own platform.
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
    tar -xzf /tmp/railpack.tar.gz -C /usr/local/bin railpack && \
    tar -xzf /tmp/railpack.tar.gz -O LICENSE >/railpack.LICENSE
# BuildKit's licence, which its image doesn't carry, from the release
# buildctl comes from.
ADD --chmod=644 --checksum=sha256:c71d239df91726fc519c6eb72d318ec65820627232b2f796219e87dcf35d0ab4 https://raw.githubusercontent.com/moby/buildkit/v0.35.1/LICENSE /buildkit.LICENSE

# tini is PID 1: it reaps what a killed build step's children leave behind.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS builder
LABEL org.opencontainers.image.licenses=MIT
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tini && rm -rf /var/lib/apt/lists/*
# meridian-builder runs as meridian-builder, never as root: it only runs
# buildctl and railpack, reaches buildkitd on a socket install.sh gives its
# group, and reads the registry's lock, which install.sh gives that group
# too. uid and gid 65532, as install.sh has them.
RUN groupadd --system --gid 65532 meridian-builder && \
    useradd meridian-builder --system --uid 65532 --gid 65532 --create-home --shell /usr/sbin/nologin
COPY --from=buildkit /usr/bin/buildctl /usr/local/bin/buildctl
COPY --from=railpack /usr/local/bin/railpack /usr/local/bin/railpack
COPY --from=build /meridian-builder /usr/local/bin/meridian-builder
# The licences of what it ships: Meridian's, its crates', and BuildKit's and
# Railpack's, whose binaries it carries.
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=licences /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
COPY --from=railpack /buildkit.LICENSE /usr/share/doc/buildkit/LICENSE
COPY --from=railpack /railpack.LICENSE /usr/share/doc/railpack/LICENSE
USER 65532:65532
# The release tag. Releases pass it as a build arg; the binary reads it at
# run time.
ARG VERSION=dev
# A panic prints where it happened; errors don't pay for a backtrace.
ENV MERIDIAN_VERSION=$VERSION \
    RUST_BACKTRACE=1 \
    RUST_LIB_BACKTRACE=0
ENTRYPOINT ["/usr/bin/tini", "--", "meridian-builder"]
CMD ["run"]

# meridian-node sets up Meridian's firewall rules with iptables, cuts the
# connections of an address another project took with conntrack, meridian0's
# address and route with ip, and its WireGuard peers with wg. Last, so a
# build without --target makes this one.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS node
LABEL org.opencontainers.image.licenses=MIT
RUN apt-get update && apt-get install -y --no-install-recommends iptables conntrack iproute2 wireguard-tools ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /meridian-node /usr/local/bin/meridian-node
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=licences /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
# The release tag. Releases pass it as a build arg; the binary reads it at
# run time. Its proxy image is the one this tag names.
ARG VERSION=dev
ENV MERIDIAN_VERSION=$VERSION \
    RUST_BACKTRACE=1 \
    RUST_LIB_BACKTRACE=0
ENTRYPOINT ["meridian-node"]
CMD ["run"]
