# syntax=docker/dockerfile:1
# check=error=true

# Meridian: the Go server, the Next.js server it runs, and the Kamal config
# parser. Production only:
# docker build -t meridian .
# docker run -d -p 127.0.0.1:3000:80 -v meridian:/rails/storage -e SECRET_KEY_BASE=$(openssl rand -hex 64) -e MERIDIAN_URL=http://localhost:3000 meridian
#
# Everything lives under /rails, the path every install before v0.2.0 mounts
# its data volume at (config/deploy.yml). Moving it would strand that data.

# The Ruby parser/.ruby-version names. It runs the config parser, and nothing else.
ARG RUBY_VERSION=4.0.10

# The Go server, as one static binary.
FROM docker.io/library/golang:1.27 AS server
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server/ ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -o /out/meridian ./cmd/meridian

# The Next.js server, as its standalone output: only the modules it needs.
FROM docker.io/library/node:24-slim AS web
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0 \
    NEXT_TELEMETRY_DISABLED=1
RUN corepack enable
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build:standalone

# The config parser's gems: Kamal and what it needs.
FROM docker.io/library/ruby:$RUBY_VERSION-slim AS parser
RUN apt-get update -qq && \
    apt-get install --no-install-recommends -y build-essential && \
    rm -rf /var/lib/apt/lists /var/cache/apt/archives
ENV BUNDLE_DEPLOYMENT=1 \
    BUNDLE_PATH=/usr/local/bundle \
    BUNDLE_WITHOUT=development:test
WORKDIR /src/parser
COPY parser/Gemfile parser/Gemfile.lock ./
RUN bundle install && \
    rm -rf "${BUNDLE_PATH}"/ruby/*/cache

# Final stage for the app image. Ruby and its libraries come from the image
# built for them; Node is one binary.
FROM docker.io/library/ruby:$RUBY_VERSION-slim

# Kamal only boots images labelled with their service.
LABEL service="meridian"

# The release tag, shown in the account menu. Releases pass it as a build arg.
ARG VERSION=dev

# sqlite3 is for one-off backups (docs/operate/backups.mdx); nothing runs it.
RUN apt-get update -qq && \
    apt-get install --no-install-recommends -y procps sqlite3 sudo tini && \
    rm -rf /var/lib/apt/lists /var/cache/apt/archives

# Meridian runs as meridian, which owns the data: uid 1000, as before v0.2.0,
# so existing volumes stay its own. The web server runs as meridian-web and
# Kamal configs are parsed as meridian-parse: neither can read the database or
# Meridian's environment. meridian may run only env, and only as those users,
# which can do less than it can. Without a pty, sudo hands the
# web server's stdin straight through, so closing it stops the web server.
RUN groupadd --system --gid 1000 meridian && \
    useradd meridian --uid 1000 --gid 1000 --create-home --shell /bin/bash && \
    groupadd --system --gid 1001 meridian-parse && \
    useradd meridian-parse --system --uid 1001 --gid 1001 --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin && \
    groupadd --system --gid 1002 meridian-web && \
    useradd meridian-web --system --uid 1002 --gid 1002 --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin && \
    printf '%s\n' \
      'Defaults:meridian !use_pty, !lecture' \
      'meridian ALL=(meridian-parse) NOPASSWD: /usr/bin/env' \
      'meridian ALL=(meridian-web) NOPASSWD: /usr/bin/env' > /etc/sudoers.d/meridian && \
    chmod 0440 /etc/sudoers.d/meridian && \
    visudo --check --quiet

WORKDIR /rails

# Owned by root, so neither user can change the code it runs. The Ruby image
# makes /usr/local/bundle world-writable (1777), and COPY keeps that: without
# the chmod, meridian-parse could leave Bundler config where the parse reads it.
COPY --from=web /usr/local/bin/node /usr/local/bin/node
COPY --from=parser /usr/local/bundle /usr/local/bundle
RUN chmod 0755 /usr/local/bundle
COPY --from=server /out/meridian /rails/bin/meridian
COPY --from=web /src/web/.next/standalone /rails/web
COPY parser/ /rails/parser/

# A fresh named volume takes the owner of the directory it is mounted on.
# /rails/public/assets is empty: deploy files from before v0.2.0 set
# asset_path, and Kamal stops a deploy when the image has no such directory. Only /tmp and /dev/shm
# stay writable by every user: what meridian-parse leaves there is deleted
# before and after each parse.
RUN install --directory --owner=meridian --group=meridian --mode=0700 /rails/storage && \
    install --directory --mode=0755 /rails/public/assets && \
    chmod 0755 /var/tmp /run/lock

# HTTP_PORT, the port before v0.2.0 too; PORT is not read.
# /rails/bin on PATH, so `docker exec <container> meridian setup-code` works,
# as the first-run page says. GEM_PATH, with no trailing ":", leaves the
# user's own gem directory out of RubyGems' path, and BUNDLE_APP_CONFIG is
# root's: neither RubyGems nor Bundler reads a directory a parse could write.
ENV HTTP_PORT=80 \
    PATH="/rails/bin:$PATH" \
    MERIDIAN_DATA_DIR=/rails/storage \
    MERIDIAN_WEB_DIR=/rails/web \
    MERIDIAN_WEB_USER=meridian-web \
    MERIDIAN_PARSE_USER=meridian-parse \
    MERIDIAN_PARSER_DIR=/rails/parser \
    BUNDLE_DEPLOYMENT=1 \
    BUNDLE_PATH=/usr/local/bundle \
    BUNDLE_WITHOUT=development:test \
    BUNDLE_APP_CONFIG=/usr/local/bundle \
    GEM_PATH=/usr/local/bundle \
    MERIDIAN_VERSION=$VERSION
USER 1000:1000

# tini is PID 1 and reaps any process orphaned in the container; its only
# child is the Go server, which runs the web server. tini passes docker stop's
# SIGTERM on to the Go server and exits with its status.
ENTRYPOINT ["/usr/bin/tini", "--"]
EXPOSE 80
CMD ["/rails/bin/meridian"]
