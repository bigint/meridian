# syntax=docker/dockerfile:1
# check=error=true

# Meridian: the Go server and the web app it serves. Production only.
# It keeps no data of its own: its records are in Postgres, its history in
# ClickHouse. Build it from the repository root, which holds the Go
# module:
#
#   docker build -t meridian .
#   docker run -d -p 127.0.0.1:3000:80 -e MERIDIAN_DATABASE_URL=postgres://… -e MERIDIAN_CLICKHOUSE_URL=http://… -e MERIDIAN_SECRET_KEY=$(openssl rand -hex 64) -e MERIDIAN_SECRETS_KEY=$(openssl rand -base64 32) -e MERIDIAN_URL=http://localhost:3000 meridian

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
COPY server/ server/
# The version is not compiled in: the image sets it below, so a release
# reuses this build from main's cache. The licences of the modules the binary
# links, with their texts, which their licences ask to travel with it, are
# listed from the same modules.
ARG TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    export CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" \
 && go build -trimpath -ldflags="-s -w" -o /meridian ./server \
 && bin/licences ./server > /THIRD_PARTY_LICENSES

# The web app, built to static files the server serves. Built on the build
# machine's own platform, since the output is JavaScript: an arm64 image
# doesn't build it under emulation.
FROM --platform=$BUILDPLATFORM docker.io/library/node:24-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8 AS web
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0
RUN corepack enable
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
COPY web/patches ./patches
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build
# The licences of the npm packages whose code the build can carry (the
# production dependencies and theirs), with the texts each package ships,
# which their licences ask to travel with them: the bundle keeps their code
# but not their licence files. Every licence file in a package counts, so the
# ones of the code it bundles into its own are there too.
RUN pnpm licenses list --prod --json > /tmp/licenses.json && node <<'EOF'
const { readdirSync, readFileSync, writeFileSync } = require("node:fs");
const { join, relative, sep } = require("node:path");

const licenceFile = /^(licen[cs]e|copying|notice)([.-].*)?$/i;
const rule = "=".repeat(80);
const thin = "-".repeat(80);

// Every licence file in a package, but not in the packages it nests.
const licenceFiles = (dir) =>
  readdirSync(dir, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile() && licenceFile.test(entry.name))
    .map((entry) => relative(dir, join(entry.parentPath, entry.name)))
    .filter((path) => !path.split(sep).includes("node_modules"))
    .sort((a, b) => a.split(sep).length - b.split(sep).length || a.localeCompare(b));

// pnpm groups the packages by licence, each with its versions and where each
// version is installed, in the same order.
const listed = JSON.parse(readFileSync("/tmp/licenses.json", "utf8"));
const sections = new Map();
for (const [license, packages] of Object.entries(listed)) {
  for (const pkg of packages) {
    pkg.versions.forEach((version, i) => {
      const id = `${pkg.name} ${version}`;
      if (sections.has(id)) return;
      const dir = pkg.paths[i];
      const files = licenceFiles(dir);
      const texts = files.length
        ? files.map((file) => `${file}:\n\n${readFileSync(join(dir, file), "utf8").trim()}\n`)
        : ["The package carries no licence text of its own.\n"];
      sections.set(id, `\n${rule}\n${id}, ${license}\n${thin}\n\n${texts.join("\n")}`);
    });
  }
}
if (sections.size === 0) throw new Error("no packages in the licence list");

const header =
  "The npm packages Meridian's web app is built from, the licences they\n" +
  "come under, and the licence texts each one carries.\n";
writeFileSync(
  "/THIRD_PARTY_LICENSES",
  header + [...sections.keys()].sort().map((id) => sections.get(id)).join("")
);
EOF

# Final stage for the app image.
FROM docker.io/library/debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
LABEL org.opencontainers.image.licenses=MIT

RUN apt-get update -qq && \
    apt-get install --no-install-recommends -y tini ca-certificates && \
    rm -rf /var/lib/apt/lists /var/cache/apt/archives

# Meridian runs as meridian, uid 1000.
RUN groupadd --system --gid 1000 meridian && \
    useradd meridian --uid 1000 --gid 1000 --create-home --shell /bin/bash

WORKDIR /meridian

# Owned by root, so the server can't change the code it runs or serves.
COPY --from=build /meridian /meridian/bin/meridian
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=build /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
COPY --from=web /THIRD_PARTY_LICENSES /usr/share/doc/meridian/web/THIRD_PARTY_LICENSES
COPY --from=web /src/web/dist /meridian/web

# Only /tmp and /dev/shm stay writable by every user.
RUN chmod 0755 /var/tmp /run/lock

# The release tag, shown in the account menu. Releases pass it as a build
# arg; the binary reads it at run time.
ARG VERSION=dev

# /meridian/bin on PATH, so `docker exec <container> meridian setup-code` works,
# as the first-run page says.
ENV PORT=80 \
    PATH="/meridian/bin:$PATH" \
    MERIDIAN_WEB_DIR=/meridian/web \
    MERIDIAN_VERSION=$VERSION
USER 1000:1000

# tini is PID 1 and reaps any process orphaned in the container; its only
# child is the Go server. tini passes docker stop's SIGTERM on to the
# server and exits with its status.
ENTRYPOINT ["/usr/bin/tini", "--"]
EXPOSE 80
CMD ["/meridian/bin/meridian"]

# /up answers 200 once Postgres answers. The host check leaves it out, so a
# plain local request reaches it.
HEALTHCHECK --interval=30s --timeout=5s --start-period=2m \
  CMD ["/meridian/bin/meridian", "healthcheck"]
