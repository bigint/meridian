# syntax=docker/dockerfile:1
# check=error=true

# The meridian-node image. Build it from the repository root, which holds
# the Go module:
#
#   docker build -f node/Dockerfile .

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
COPY node/ node/
# The version is not compiled in: the image sets it below, so a release
# reuses this build from main's cache. The licences of the modules the binary
# links, with their texts, which their licences ask to travel with it, are
# listed from the same modules.
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    export CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" \
 && go build -trimpath -ldflags="-s -w" -o /meridian-node ./node \
 && bin/licences ./node > /THIRD_PARTY_LICENSES

# meridian-node sets up Meridian's firewall rules with iptables and cuts the
# connections of an address another project took with conntrack.
FROM debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
LABEL org.opencontainers.image.licenses=MIT
RUN apt-get update && apt-get install -y --no-install-recommends iptables conntrack ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /meridian-node /usr/local/bin/meridian-node
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=build /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
# The release tag. Releases pass it as a build arg; the binary reads it at
# run time.
ARG VERSION=dev
ENV MERIDIAN_VERSION=$VERSION
ENTRYPOINT ["meridian-node"]
CMD ["run"]
