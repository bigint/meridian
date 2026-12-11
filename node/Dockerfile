# syntax=docker/dockerfile:1
# check=error=true

# The meridian-node image. Build it from the repository root, which holds
# the Cargo workspace:
#
#   docker build -f node/Dockerfile .
#
# The binary is cross-compiled to static musl on the build machine's own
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
# The version is not compiled in: the image sets it below, so a release
# reuses this build from main's cache. The target directory goes in the
# same step: this layer changes with every commit, so caching the build
# output in it would only cost upload time.
RUN cargo zigbuild --release --locked --target "$(cat /triple)" -p meridian-node \
 && cp "target/$(cat /triple)/release/meridian-node" /meridian-node \
 && rm -rf target

# The licences of the crates the binary links, with their texts, which
# their licences ask to travel with it. A stage of its own, so it runs
# beside the build. Every crate is fetched first, so cargo-about reads them
# offline.
FROM toolchain AS licences
COPY . .
RUN cargo fetch --locked \
 && cargo about generate --frozen --fail --target "$(cat /triple)" -m node/Cargo.toml -o /THIRD_PARTY_LICENSES about.hbs

# meridian-node sets up Meridian's firewall rules with iptables and cuts the
# connections of an address another project took with conntrack.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
LABEL org.opencontainers.image.licenses=MIT
RUN apt-get update && apt-get install -y --no-install-recommends iptables conntrack ca-certificates && rm -rf /var/lib/apt/lists/*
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
