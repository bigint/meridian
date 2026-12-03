FROM golang:1.27 AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /kaji ./cmd/kaji

# kaji build drives BuildKit with buildctl and plans images with Railpack.
FROM moby/buildkit:v0.35.1 AS buildkit

FROM debian:12-slim AS railpack
ARG RAILPACK_VERSION=0.45.0
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl && \
    case "$TARGETARCH" in arm64) arch=arm64 ;; *) arch=x86_64 ;; esac && \
    curl -fsSL "https://github.com/railwayapp/railpack/releases/download/v${RAILPACK_VERSION}/railpack-v${RAILPACK_VERSION}-${arch}-unknown-linux-musl.tar.gz" | tar -xz -C /usr/local/bin railpack

# kaji node sets up the mesh's firewall rules with iptables.
FROM debian:12-slim
RUN apt-get update && apt-get install -y --no-install-recommends iptables ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=buildkit /usr/bin/buildctl /usr/local/bin/buildctl
COPY --from=railpack /usr/local/bin/railpack /usr/local/bin/railpack
COPY --from=build /kaji /usr/local/bin/kaji
ENTRYPOINT ["kaji"]
CMD ["node"]
