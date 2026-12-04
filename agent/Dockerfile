# The agent's image. Build it from the repository root, which holds the
# Cargo workspace:
#
#   docker build -f agent/Dockerfile .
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
RUN cargo chef cook --release --zigbuild --target "$(cat /triple)" -p meridian-agent --recipe-path recipe.json
COPY . .
RUN MERIDIAN_VERSION="$VERSION" cargo zigbuild --release --locked --target "$(cat /triple)" -p meridian-agent \
 && cp "target/$(cat /triple)/release/meridian-agent" /meridian-agent

# Runs as nonroot: the Docker socket is mounted read-only and only read.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /meridian-agent /meridian-agent
ENTRYPOINT ["/meridian-agent"]
