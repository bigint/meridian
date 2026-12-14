# syntax=docker/dockerfile:1
# check=error=true

# The meridian-proxy image. Build it from the repository root, which holds
# the Go module:
#
#   docker build -f proxy/Dockerfile .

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
COPY proxy/ proxy/
# An empty directory, for the ones below the proxy owns: distroless has no
# shell to make them.
RUN mkdir /owned
# DB-IP's IP to Country Lite, which GeoDNS places visitors by. Pinned by
# checksum: bump the month and the sum together (DB-IP keeps only recent
# months). Licensed CC BY 4.0, credited in THIRD_PARTY_LICENSES below.
ADD --checksum=sha256:377db6bea7629904eace4bfc84291d1bf9008bc05c71a1b24af2ffa37b10c521 \
    https://download.db-ip.com/free/dbip-country-lite-2026-12.mmdb.gz /geoip.mmdb.gz
RUN gunzip /geoip.mmdb.gz && chmod 0644 /geoip.mmdb
# The version is not compiled in: the image sets it below, so a release
# reuses this build from main's cache. The licences of the modules the binary
# links, with their texts, which their licences ask to travel with it, are
# listed from the same modules.
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    export CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" \
 && go build -trimpath -ldflags="-s -w" -o /meridian-proxy ./proxy \
 && bin/licences ./proxy > /THIRD_PARTY_LICENSES \
 && printf '\n%s\n\n%s\n' "DB-IP IP to Country Lite (geoip.mmdb)" \
      "IP Geolocation by DB-IP (https://db-ip.com), licensed under CC BY 4.0: https://creativecommons.org/licenses/by/4.0/" \
      >> /THIRD_PARTY_LICENSES

FROM gcr.io/distroless/static-debian13@sha256:4c2cd1dee442c9a99924a378c7c126fac8fef14771579ef567c3f2bdd7a5122a
LABEL org.opencontainers.image.licenses=MIT
COPY --from=build /meridian-proxy /usr/local/bin/meridian-proxy
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=build /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
COPY --from=build /geoip.mmdb /usr/share/meridian/geoip.mmdb
# The proxy runs as distroless's nonroot user, never as root: it serves the
# internet. Its state and its control socket are its own: Docker gives an
# empty volume mounted on either these directories' owner.
COPY --from=build --chown=65532:65532 /owned /var/lib/meridian-proxy
COPY --from=build --chown=65532:65532 /owned /run/meridian-proxy
USER 65532:65532
# The release tag. Releases pass it as a build arg; the binary reads it at
# run time.
ARG VERSION=dev
ENV MERIDIAN_VERSION=$VERSION
ENTRYPOINT ["meridian-proxy"]
CMD ["run"]
# Healthy while the control socket answers.
HEALTHCHECK --interval=15s --timeout=5s CMD ["meridian-proxy", "list"]
