FROM golang:1.27 AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=${VERSION}" -o /kaji ./cmd/kaji

# kaji node sets up the mesh's firewall rules with iptables.
FROM debian:12-slim
RUN apt-get update && apt-get install -y --no-install-recommends iptables ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /kaji /usr/local/bin/kaji
ENTRYPOINT ["kaji"]
CMD ["node"]
