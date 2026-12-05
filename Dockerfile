# syntax=docker/dockerfile:1
# check=error=true

# Meridian: the Rust server and the Next.js server it runs. Production only.
# It keeps no data of its own: its records are in Postgres, its history in
# ClickHouse. Build it from the repository root, which holds the Cargo
# workspace:
#
#   docker build -t meridian .
#   docker run -d -p 127.0.0.1:3000:80 -e MERIDIAN_DATABASE_URL=postgres://… -e MERIDIAN_CLICKHOUSE_URL=http://… -e MERIDIAN_SECRET_KEY=$(openssl rand -hex 64) -e MERIDIAN_URL=http://localhost:3000 meridian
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

FROM chef AS server
ARG TARGETARCH
RUN case "$TARGETARCH" in \
      arm64) echo aarch64-unknown-linux-musl ;; \
      *) echo x86_64-unknown-linux-musl ;; \
    esac > /triple
# The toolchain rust-toolchain.toml pins, with the target's standard library.
COPY rust-toolchain.toml ./
RUN rustup toolchain install && rustup target add "$(cat /triple)"
COPY --from=plan /src/recipe.json ./
RUN cargo chef cook --release --locked --zigbuild --target "$(cat /triple)" -p meridian-server --recipe-path recipe.json
COPY Cargo.toml Cargo.lock about.toml about.hbs ./
COPY proto/ proto/
COPY proxy/ proxy/
COPY node/ node/
COPY server/ server/
# The licences of the crates the server links, with their texts, which
# their licences ask to travel with it. Every crate is fetched first, so
# cargo-about reads them offline.
RUN cargo fetch --locked \
 && cargo about generate --frozen --fail --target "$(cat /triple)" -m server/Cargo.toml -o /THIRD_PARTY_LICENSES about.hbs
# Only the last steps see the version and the repository, so a release
# reuses the cached dependency build. The repository, owner/name on GitHub,
# is where the join lines fetch install.sh from, and its owner's GHCR where
# the images come from by default, so a fork's release is the fork's own.
ARG VERSION=dev
ARG REPOSITORY=bigint/meridian
# The target directory goes in the same step: this layer changes with every
# commit, so caching the build output in it would only cost upload time.
RUN MERIDIAN_VERSION="$VERSION" MERIDIAN_REPOSITORY="$REPOSITORY" cargo zigbuild --release --locked --target "$(cat /triple)" -p meridian-server \
 && cp "target/$(cat /triple)/release/meridian" /meridian \
 && rm -rf target

# The Next.js server, as its standalone output: only the modules it needs.
# Built on the build machine's own platform, since the output is JavaScript:
# an arm64 image doesn't build it under emulation.
FROM --platform=$BUILDPLATFORM docker.io/library/node:24-slim@sha256:f3690d9da7fcdea20facb2f14f08cbd0f6e442164d8b4bae44f11e850597b48f AS web
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0 \
    NEXT_TELEMETRY_DISABLED=1
RUN corepack enable
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
COPY web/patches ./patches
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build:standalone
# The licences of the npm packages the standalone output carries, with the
# texts each package ships, which their licences ask to travel with them:
# Next's file tracing copies their code but leaves their licence files
# behind. Every licence file in a package counts, so the ones of the code
# Next bundles into its own are there too.
RUN node <<'EOF'
const { readdirSync, readFileSync, writeFileSync } = require("node:fs");
const { join, relative, sep } = require("node:path");

const shipped = ".next/standalone/node_modules/.pnpm";
const installed = "node_modules/.pnpm";
const licenceFile = /^(licen[cs]e|copying|notice)([.-].*)?$/i;
const rule = "=".repeat(80);
const thin = "-".repeat(80);

// Real directories only: the symlinks beside them point at other packages'
// own entries.
const directories = (dir) =>
  readdirSync(dir, { withFileTypes: true }).filter((entry) => entry.isDirectory());

// Each package the output carries, as its path under node_modules/.pnpm.
const packages = directories(shipped)
  .filter((entry) => entry.name !== "node_modules")
  .flatMap((entry) => {
    const modules = join(entry.name, "node_modules");
    return directories(join(shipped, modules)).flatMap((dir) =>
      dir.name.startsWith("@")
        ? directories(join(shipped, modules, dir.name)).map((scoped) => join(modules, dir.name, scoped.name))
        : [join(modules, dir.name)]
    );
  });

// Every licence file in a package, but not in the packages it nests.
const licenceFiles = (dir) =>
  readdirSync(dir, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile() && licenceFile.test(entry.name))
    .map((entry) => relative(dir, join(entry.parentPath, entry.name)))
    .filter((path) => !path.split(sep).includes("node_modules"))
    .sort((a, b) => a.split(sep).length - b.split(sep).length || a.localeCompare(b));

const named = (license) => (typeof license === "string" ? license : (license?.type ?? "no licence named"));

const sections = new Map();
for (const path of packages) {
  const dir = join(installed, path);
  const pkg = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
  const id = `${pkg.name} ${pkg.version}`;
  if (sections.has(id)) continue;
  const files = licenceFiles(dir);
  const texts = files.length
    ? files.map((file) => `${file}:\n\n${readFileSync(join(dir, file), "utf8").trim()}\n`)
    : ["The package carries no licence text of its own.\n"];
  sections.set(id, `\n${rule}\n${id}, ${named(pkg.license)}\n${thin}\n\n${texts.join("\n")}`);
}
if (sections.size === 0) throw new Error("no packages in the standalone output");

const header =
  "The npm packages Meridian's web server runs in this image, the licences\n" +
  "they come under, and the licence texts each one carries.\n";
writeFileSync(
  "/THIRD_PARTY_LICENSES",
  header + [...sections.keys()].sort().map((id) => sections.get(id)).join("")
);
EOF

# Node for the image's own platform. Only copied from, so nothing runs
# emulated.
FROM docker.io/library/node:24-slim@sha256:f3690d9da7fcdea20facb2f14f08cbd0f6e442164d8b4bae44f11e850597b48f AS node

# Final stage for the app image. Node is one binary.
FROM docker.io/library/debian:trixie-slim@sha256:8aa5a7bf5a1955bddbe7d74fcdd0b91ab30e74362a8b73af672b0481b35b44a0
LABEL org.opencontainers.image.licenses=MIT

# The release tag, shown in the account menu. Releases pass it as a build arg.
ARG VERSION=dev

RUN apt-get update -qq && \
    apt-get install --no-install-recommends -y sudo tini ca-certificates && \
    rm -rf /var/lib/apt/lists /var/cache/apt/archives

# Meridian runs as meridian, uid 1000. The web server runs as meridian-web: it
# can't read Meridian's environment, which holds the database's password.
# meridian may run only env, and only as that user, which can do less than it
# can. Without a pty, sudo hands the web server's stdin straight through, so
# closing it stops the web server.
RUN groupadd --system --gid 1000 meridian && \
    useradd meridian --uid 1000 --gid 1000 --create-home --shell /bin/bash && \
    groupadd --system --gid 1002 meridian-web && \
    useradd meridian-web --system --uid 1002 --gid 1002 --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin && \
    printf '%s\n' \
      'Defaults:meridian !use_pty, !lecture' \
      'meridian ALL=(meridian-web) NOPASSWD: /usr/bin/env' > /etc/sudoers.d/meridian && \
    chmod 0440 /etc/sudoers.d/meridian && \
    visudo --check --quiet

WORKDIR /meridian

# Owned by root, so the web user can't change the code it runs.
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=server /meridian /meridian/bin/meridian
COPY LICENSE /usr/share/doc/meridian/LICENSE
COPY --from=server /THIRD_PARTY_LICENSES /usr/share/doc/meridian/THIRD_PARTY_LICENSES
COPY --from=web /THIRD_PARTY_LICENSES /usr/share/doc/meridian/web/THIRD_PARTY_LICENSES
# Node's licence, with those of what its binary bundles: OpenSSL, V8, ICU
# and the rest.
COPY --from=node /usr/local/LICENSE /usr/share/doc/node/LICENSE
COPY --from=web /src/web/.next/standalone /meridian/web

# Only /tmp and /dev/shm stay writable by every user.
RUN chmod 0755 /var/tmp /run/lock

# /meridian/bin on PATH, so `docker exec <container> meridian setup-code` works,
# as the first-run page says. A panic prints where it happened; errors don't
# pay for a backtrace.
ENV PORT=80 \
    PATH="/meridian/bin:$PATH" \
    MERIDIAN_WEB_DIR=/meridian/web \
    MERIDIAN_WEB_USER=meridian-web \
    MERIDIAN_VERSION=$VERSION \
    RUST_BACKTRACE=1 \
    RUST_LIB_BACKTRACE=0
USER 1000:1000

# tini is PID 1 and reaps any process orphaned in the container; its only
# child is the Rust server, which runs the web server. tini passes docker
# stop's SIGTERM on to the server and exits with its status.
ENTRYPOINT ["/usr/bin/tini", "--"]
EXPOSE 80
CMD ["/meridian/bin/meridian"]

# /up answers 200 once Postgres answers and the web server is ready. The host
# check and the HTTPS redirect leave it out, so a plain local request reaches
# it.
HEALTHCHECK --interval=30s --timeout=5s --start-period=2m \
  CMD ["node", "-e", "fetch('http://127.0.0.1:' + process.env.PORT + '/up').then((r) => process.exit(r.ok ? 0 : 1), () => process.exit(1))"]
