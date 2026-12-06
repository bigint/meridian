# syntax=docker/dockerfile:1
# check=error=true

# Meridian: the Rust server and the web app it serves. Production only.
# It keeps no data of its own: its records are in Postgres, its history in
# ClickHouse. Build it from the repository root, which holds the Cargo
# workspace:
#
#   docker build -t meridian .
#   docker run -d -p 127.0.0.1:3000:80 -e MERIDIAN_DATABASE_URL=postgres://… -e MERIDIAN_CLICKHOUSE_URL=http://… -e MERIDIAN_SECRET_KEY=$(openssl rand -hex 64) -e MERIDIAN_SECRETS_KEY=$(openssl rand -base64 32) -e MERIDIAN_URL=http://localhost:3000 meridian
#
# The server is cross-compiled to static musl on the build machine's own
# platform with cargo-zigbuild, so a multi-platform build needs no emulation.

FROM --platform=$BUILDPLATFORM ghcr.io/rust-cross/cargo-zigbuild:0.24.1@sha256:3abe26afb5537ea225c223c6790c1bf056271ef51ea52d2c4e343c569c8f129a AS chef
# cargo-about lists the licences of the crates a binary links.
RUN cargo install --locked cargo-chef@0.1.78 && \
    cargo install --locked --features cli cargo-about@0.9.3
WORKDIR /src

# The dependency recipe changes only when a manifest does, so the
# dependencies' build below stays cached across code changes. Every crate is
# copied: the workspace needs all of its members.
FROM chef AS plan
COPY Cargo.toml Cargo.lock rust-toolchain.toml ./
COPY proto/ proto/
COPY proxy/ proxy/
COPY node/ node/
COPY server/ server/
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

FROM toolchain AS server
COPY --from=plan /src/recipe.json ./
RUN cargo chef cook --release --locked --zigbuild --target "$(cat /triple)" -p meridian-server --recipe-path recipe.json
COPY Cargo.toml Cargo.lock ./
COPY proto/ proto/
COPY proxy/ proxy/
COPY node/ node/
COPY server/ server/
# The version and the repository are not compiled in: the image sets them
# below, so a release reuses this build from main's cache. The target
# directory goes in the same step: this layer changes with every commit, so
# caching the build output in it would only cost upload time.
RUN cargo zigbuild --release --locked --target "$(cat /triple)" -p meridian-server \
 && cp "target/$(cat /triple)/release/meridian" /meridian \
 && rm -rf target

# The licences of the crates the server links, with their texts, which
# their licences ask to travel with it. A stage of its own, so it runs
# beside the build. Every crate is fetched first, so cargo-about reads them
# offline.
FROM toolchain AS licences
COPY Cargo.toml Cargo.lock about.toml about.hbs ./
COPY proto/ proto/
COPY proxy/ proxy/
COPY node/ node/
COPY server/ server/
RUN cargo fetch --locked \
 && cargo about generate --frozen --fail --target "$(cat /triple)" -m server/Cargo.toml -o /THIRD_PARTY_LICENSES about.hbs

# The web app, built to static files the server serves. Built on the build
# machine's own platform, since the output is JavaScript: an arm64 image
# doesn't build it under emulation.
FROM --platform=$BUILDPLATFORM docker.io/library/node:24-slim@sha256:f3690d9da7fcdea20facb2f14f08cbd0f6e442164d8b4bae44f11e850597b48f AS web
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
COPY --from=server /meridian /meridian/bin/meridian
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=licences /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
COPY --from=web /THIRD_PARTY_LICENSES /usr/share/doc/meridian/web/THIRD_PARTY_LICENSES
COPY --from=web /src/web/dist /meridian/web

# Only /tmp and /dev/shm stay writable by every user.
RUN chmod 0755 /var/tmp /run/lock

# The release tag, shown in the account menu, and the repository, owner/name
# on GitHub, where the join lines fetch install.sh from, and whose owner's
# GHCR the images come from by default, so a fork's release is the fork's
# own. Releases pass both as build args; the binary reads them at run time.
ARG VERSION=dev
ARG REPOSITORY=bigint/meridian

# /meridian/bin on PATH, so `docker exec <container> meridian setup-code` works,
# as the first-run page says. A panic prints where it happened; errors don't
# pay for a backtrace.
ENV PORT=80 \
    PATH="/meridian/bin:$PATH" \
    MERIDIAN_WEB_DIR=/meridian/web \
    MERIDIAN_VERSION=$VERSION \
    MERIDIAN_REPOSITORY=$REPOSITORY \
    RUST_BACKTRACE=1 \
    RUST_LIB_BACKTRACE=0
USER 1000:1000

# tini is PID 1 and reaps any process orphaned in the container; its only
# child is the Rust server. tini passes docker stop's SIGTERM on to the
# server and exits with its status.
ENTRYPOINT ["/usr/bin/tini", "--"]
EXPOSE 80
CMD ["/meridian/bin/meridian"]

# /up answers 200 once Postgres answers. The host check leaves it out, so a
# plain local request reaches it.
HEALTHCHECK --interval=30s --timeout=5s --start-period=2m \
  CMD ["/meridian/bin/meridian", "healthcheck"]
