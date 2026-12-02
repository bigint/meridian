# A GitHub Actions self-hosted runner with Kaji, for the lab network.
# Built with the repository's kaji/ as the named context "kaji" (see compose.yml).
FROM golang:1.27 AS build
WORKDIR /src
COPY --from=kaji go.mod go.sum ./
RUN go mod download
COPY --from=kaji . .
RUN CGO_ENABLED=0 go build -trimpath -o /kaji ./cmd/kaji

FROM ubuntu:26.04
ARG RUNNER_VERSION=2.338.2
ENV DEBIAN_FRONTEND=noninteractive RUNNER_ALLOW_RUNASROOT=1
RUN apt-get update && apt-get install -y --no-install-recommends \
      ca-certificates curl git jq openssh-client sudo \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /kaji /usr/local/bin/kaji
WORKDIR /runner
RUN arch=$(uname -m | sed 's/aarch64/arm64/; s/x86_64/x64/') \
    && curl -fsSL "https://github.com/actions/runner/releases/download/v${RUNNER_VERSION}/actions-runner-linux-${arch}-${RUNNER_VERSION}.tar.gz" | tar xz \
    && ./bin/installdependencies.sh >/dev/null
COPY entrypoint.sh /usr/local/bin/lab-runner
ENTRYPOINT ["/usr/local/bin/lab-runner"]
