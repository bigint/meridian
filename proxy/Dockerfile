# syntax=docker/dockerfile:1
# check=error=true

# The meridian-proxy image. Build it from the repository root, which holds
# the Cargo workspace:
#
#   docker build -f proxy/Dockerfile .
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
RUN cargo chef cook --release --locked --zigbuild --target "$(cat /triple)" -p meridian-proxy --recipe-path recipe.json
COPY . .
# The licences of the crates the binary links, with their texts, which
# their licences ask to travel with it. Every crate is fetched first, so
# cargo-about reads them offline.
RUN cargo fetch --locked \
 && cargo about generate --frozen --fail --target "$(cat /triple)" -m proxy/Cargo.toml -o /THIRD_PARTY_LICENSES about.hbs
# An empty directory, for the ones below the proxy owns: distroless has no
# shell to make them.
RUN mkdir /owned
# Only the last step sees the version, so a release reuses the cached
# dependency build.
ARG VERSION=dev
# The target directory goes in the same step: this layer changes with every
# commit, so caching the build output in it would only cost upload time.
RUN MERIDIAN_VERSION="$VERSION" cargo zigbuild --release --locked --target "$(cat /triple)" -p meridian-proxy \
 && cp "target/$(cat /triple)/release/meridian-proxy" /meridian-proxy \
 && rm -rf target

FROM gcr.io/distroless/static-debian13@sha256:4c2cd1dee442c9a99924a378c7c126fac8fef14771579ef567c3f2bdd7a5122a
LABEL org.opencontainers.image.licenses=MIT
COPY --from=build /meridian-proxy /usr/local/bin/meridian-proxy
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=build /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
# The proxy runs as distroless's nonroot user, never as root: it serves the
# internet. Docker lets a container's processes bind ports below 1024
# without root. Its state and its control socket are its own; a volume
# mounted on either takes the directory's owner when Docker makes it, and
# install.sh hands over the ones a proxy that ran as root left.
COPY --from=build --chown=65532:65532 /owned /var/lib/meridian-proxy
COPY --from=build --chown=65532:65532 /owned /run/meridian-proxy
USER 65532:65532
# A panic prints where it happened; errors don't pay for a backtrace.
ENV RUST_BACKTRACE=1 \
    RUST_LIB_BACKTRACE=0
ENTRYPOINT ["meridian-proxy"]
CMD ["run"]
# Healthy while the control socket answers.
HEALTHCHECK --interval=15s --timeout=5s CMD ["meridian-proxy", "list"]
