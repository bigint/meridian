# syntax=docker/dockerfile:1
# check=error=true

# The meridian-builder image. Build it from the repository root, which holds
# the Go module:
#
#   docker build -f builder/Dockerfile .

# The binary is cross-compiled for the target on the build machine's own
# platform, with cgo off, so it is static and a multi-platform build needs no
# emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c AS build
WORKDIR /src
# The modules change only when go.mod does, so their download stays cached
# across code changes.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY bin/licences bin/licences
COPY proto/ proto/
COPY builder/ builder/
# The version is not compiled in: the image sets it below, so a release
# reuses this build from main's cache. The licences of the modules the binary
# links, with their texts, which their licences ask to travel with it, are
# listed from the same modules.
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    export CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" \
 && go build -trimpath -ldflags="-s -w" -o /meridian-builder ./builder \
 && bin/licences ./builder > /THIRD_PARTY_LICENSES

# meridian-builder drives BuildKit with buildctl and plans images with
# Railpack. install.sh runs buildkitd from the same image; bin/ci checks they
# agree, that BuildKit's licence below is that release's, and that
# Railpack's version matches its frontend's.
FROM moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c AS buildkit

# Only downloads the binary for the target, and licences, so it runs on the
# build machine's own platform.
FROM --platform=$BUILDPLATFORM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0 AS railpack
ARG RAILPACK_VERSION=0.46.1
ARG RAILPACK_SHA256_AMD64=3430e5a918f53b8a55aa3a9ee7f8265c1438947ecc587bc7491397cf1d372a60
ARG RAILPACK_SHA256_ARM64=caec7d54b001862d87df480fe6b1d27991bc91910c16dfbc4cb4e65179d355ba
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
ADD --chmod=644 --checksum=sha256:c71d239df91726fc519c6eb72d318ec65820627232b2f796219e87dcf35d0ab4 https://raw.githubusercontent.com/moby/buildkit/v0.35.2/LICENSE /buildkit.LICENSE

# tini is PID 1: it reaps what a killed build step's children leave behind.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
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
# The licences of what it ships: Meridian's, its modules', and BuildKit's and
# Railpack's, whose binaries it carries.
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=build /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
COPY --from=railpack /buildkit.LICENSE /usr/share/doc/buildkit/LICENSE
COPY --from=railpack /railpack.LICENSE /usr/share/doc/railpack/LICENSE
USER 65532:65532
# The release tag. Releases pass it as a build arg; the binary reads it at
# run time.
ARG VERSION=dev
ENV MERIDIAN_VERSION=$VERSION
ENTRYPOINT ["/usr/bin/tini", "--", "meridian-builder"]
CMD ["run"]
