# Kaji and Torii: Meridian's own deployer and proxy

Status: approved direction, 2026-12-02. Implemented by `contributing/plans/2026-12-02-kaji-torii.md`.

## Why

Meridian drops Kamal. Meridian owns the deploy path end to end, in Go, under names of its own, the way Railway owns Hikari. Ruby leaves the image once the server parses configs in Go (plan B).

## Decisions

1. **Kaji runs in CI over SSH.** The flow stays: Meridian commits a version file, GitHub Actions runs `kaji deploy`, Kaji connects to each server over SSH. Meridian never touches a server and the agent stays read-only (README principles 2 and 3 keep their meaning; principle 2's wording changes in plan B).
2. **A config format of Meridian's own, clean break.** Plain YAML, no ERB, no interpolation. Existing Kamal configs convert once with `kaji import`.
3. **Torii is the proxy on every server.** One container named `torii`, ports 80 and 443, Let's Encrypt TLS, zero-downtime switches. Kaji drives it with `docker exec torii torii deploy …`; it has no network-facing admin port.
4. **The agent keeps working unchanged.** Kaji names and labels app containers exactly as the agent's `classify` expects today: name `<app>-<role>[-<destination>]-<version>`, labels `service`, `role`, `destination`. Accessories carry only `service=<app>-<accessory>`. Torii writes request lines in the same JSON shape as the traffic view reads (`msg: "Request"`, `service`, `target: "<container short id>:<port>"`, `duration` in nanoseconds, `status`, `method`, `host`, `path`, `query`, `remote_addr`, plus `req_<header>` for logged headers). Recognising the `torii` container as the proxy is plan B.
5. **Two new Go modules:** `kaji/` (`github.com/bigint/meridian/kaji`) and `torii/` (`github.com/bigint/meridian/torii`). `kaji/appconfig` is exported so the server can import it in plan B.

## Config format

One base file per app plus an optional destination overlay, next to the version files Meridian already writes:

```
config/shop.yml               # base
config/shop.production.yml    # overlay for destination "production" (optional)
config/shop.production.version
```

The overlay is merged over the base: maps merge key by key, recursively; scalars and lists replace.

```yaml
app: shop                         # [a-z0-9][a-z0-9-]*, at most 40
image: ghcr.io/acme/shop          # no tag or digest: the version is the tag
servers:                          # role name -> role; at least one
  web:
    hosts: [web-1.example.com]
    port: 3000                    # the port the app listens on in its container
    cmd: [bin/server]             # optional, overrides the image's command
    http:                         # present: Torii routes to this role
      hosts: [shop.example.com]
      tls: true
      health_path: /up            # default /up
      health_timeout: 30s         # default 30s
      log_request_headers: [Cf-Connecting-Ip, Cf-Ipcountry, Cf-Ray]
    env:                          # merged over the app's env
      clear: { WEB_CONCURRENCY: "2" }
  jobs:
    hosts: [web-1.example.com]
    cmd: [bin/jobs]
env:
  clear: { RAILS_ENV: production }
  secret: [SECRET_KEY_BASE]       # names; values come from Kaji's environment
registry:
  server: ghcr.io
  username: acme
  password: REGISTRY_PASSWORD     # a secret's name
ssh:
  user: root                      # default root
  port: 22                        # default 22
  known_hosts: config/known_hosts # optional; path relative to the repo root
volumes: ["shop_storage:/app/storage"]
labels: { meridian.kind: rails }
accessories:
  db:
    image: postgres:17            # tag required
    hosts: [db-1.example.com]
    ports: ["127.0.0.1:5432:5432"]
    cmd: []
    env: { clear: {}, secret: [POSTGRES_PASSWORD] }
    volumes: ["shop_db:/var/lib/postgresql/data"]
    network: meridian-agent       # optional; default meridian. Kaji creates it on each host
```

`secret` entries are names, or `NAME:SOURCE` to read the value from a differently named variable.

Unknown keys are errors. A config with no `servers` may omit `image`; it runs only accessories, and `kaji deploy` refuses it. Every error names its file and line.

## Kaji deploy, per host

1. Every secret named anywhere in the config is read from the environment before any host is touched; all missing names are reported at once.
2. SSH to the host (user, port from `ssh`). Key: `KAJI_SSH_KEY` (PEM text), else `SSH_AUTH_SOCK`, else `~/.ssh/id_ed25519`, `~/.ssh/id_rsa`. Host keys: `ssh.known_hosts` if set (strict); else `~/.ssh/known_hosts` if it lists the host (strict); else trust and print the fingerprint.
3. Speak the Docker Engine API through the SSH connection to `/var/run/docker.sock` (direct-streamlocal). No Docker CLI, no shell quoting.
4. Take the lock: create (never start) a container `kaji-lock-<app>[-<destination>]` labelled with the holder and time. A name conflict means another deploy holds it: fail and name the holder. `kaji lock release` removes it.
5. Ensure network `meridian` and the `torii` container exist (boot only if missing; upgrading Torii is the explicit `kaji torii upgrade`).
6. Pull `<image>:<version>` with the registry credentials as `X-Registry-Auth`.
7. For each role on the host, in config order: if a running container already has the target name and image, keep it. Otherwise rename any container with that name to `<name>_replaced_<unix seconds>`, then create and start the new one on network `meridian`, restart policy `unless-stopped`.
8. HTTP roles: `torii deploy` with target `<new short id>:<port>`. Torii health-checks it, switches, drains the old target. Other roles: the container must be running 5 seconds after start, and `healthy` within `health_timeout` if the image defines a health check.
9. On success, stop the role's other versions and remove all but the newest 5 stopped ones. On failure, stop and remove the new container, leave the old one serving, release the lock, exit non-zero.

Hosts deploy in parallel, at most `--parallel` (default 10) at once. The command fails if any host failed and lists them.

## Torii

- `torii run` serves :80 and :443, and a control API on the unix socket `/run/torii/torii.sock`. `torii deploy|remove|list` are clients of that socket.
- Routing: request host → service → current target. Unknown host: 404.
- Deploy: health-check the new target (`GET http://<target><health_path>`, 2xx/3xx passes, every 1s, up to `health_timeout`), then swap atomically; the old target drains in-flight requests for up to `drain_timeout` (default 30s). A failed check leaves the old target serving and returns an error.
- TLS: `autocert`, host policy = hosts of services with `tls: true`, cache in `/var/lib/torii/certs`. HTTP for a TLS service redirects to HTTPS, except ACME challenges.
- State: `/var/lib/torii/state.json`, written atomically after every change, loaded at start.
- Image: `ghcr.io/bigint/meridian-torii:<version>`, static binary on `gcr.io/distroless/static`.

## Out of scope here (plan B)

Meridian server parsing `appconfig` instead of `parser/kamal-parse`; removing Ruby and `parser/`; templates (`app.yml`, `edge.yml`, `agent-accessories.yml`, the CI workflow running `kaji deploy`); tunnels' accessory commands; the agent recognising `torii` as the proxy; docs, glossary, README principles; the lab runner installing Kaji instead of Kamal.
