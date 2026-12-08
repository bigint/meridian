# Meridian

Meridian is an open-source platform you run on your own servers, like a self-hosted Railway. Connect a GitHub repo, and Meridian builds it and runs it on a domain of its own, with variables, live logs, staged changes and rollback.

A meridian is the line navigators measure every position against. Here that line is Meridian's own record of what should run.

## Install

On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server, VM or LXC container, as root:

```bash
curl -fsSL https://github.com/bigint/meridian/releases/latest/download/install.sh | sh -s -- --role control,builder,node
```

Add `--url` with the HTTPS address you put in front of Meridian, which listens on the control server's `127.0.0.1:80`: a [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/) or another proxy on that server. People, the other servers and GitHub reach it there.

The servers reach each other over Meridian's own WireGuard mesh, `meridian0`, which the installer sets up with a key the server makes itself: each server has an address in `10.0.0.0/22`, and each node's containers a `/22` of `10.0.0.0/8`, so keep `10.0.0.0/8` off your servers' own networks. A server with a public address is dialled on UDP `51820`, so let that in; one behind NAT dials those, or names a port forwarded to it with `--endpoint host:port`. Servers behind the same NAT reach each other on their LAN, and any other two through the first server with a public address.

That one server runs everything. The installer prints Meridian's URL and a setup code: open the URL, create your account, connect GitHub and Cloudflare under **Settings → GitHub** and **Settings → Cloudflare**, and add a service from a repo. To add servers, press **Add server** under **Servers** and run the line it shows on each one.

The line installs the latest release, with the images that release built; add `--version` and a tag, such as `--version v1.2.3`, for another.

## Upgrade

Upgrade the control server first: run the install line again with its roles, from the new release, adding `--version` and the new release's tag:

```bash
curl -fsSL https://github.com/bigint/meridian/releases/download/v1.2.3/install.sh | sh -s -- --role control,builder,node --version v1.2.3
```

Servers don't update themselves. Every other server then shows as **Behind** under **Servers**, with what to run on it: the same line with that server's roles. A server keeps its identity, and the images it was installed from, when you run it, and stays on the release it last installed until you do.

## Principles

1. **The database is the record.** Every project, service, setting, variable and deployment lives in Meridian's database, set in the UI. There is no file to write and no repository to keep in step. A deployment is an immutable snapshot of its image, settings and variables, so a rollback is exact.
2. **Builds happen on the builder.** A build runs only on a server with the `builder` role, in BuildKit on a network of its own. Give that role to a server of its own and builds can't slow Meridian or your services; the one-server install above shares it with the control plane and the node. A failed build leaves the previous deployment serving.
3. **Nodes pull, Meridian never connects in.** Every server connects out to Meridian over HTTPS, and to the others over the mesh. Meridian holds no SSH key.
4. **Its own mesh is the network.** Meridian tells each server its WireGuard peers: the servers reach each other at their mesh addresses, and each node's containers at their own addresses through that node. Only the servers with a public address need UDP 51820 open; containers never reach a server's own address.
5. **Variables are encrypted at rest.** Only you, signed in, can read them. They never appear in logs, events or build output.
6. **Generic.** Any provider, any VM or LXC container whose kernel has WireGuard (Linux 5.6 or later). Nodes need no inbound HTTP or HTTPS: Cloudflare reaches them through the tunnel.
7. **For one person.** One account, made at first run, does everything. There are no invites and no roles.
8. **One line to install.** The control server runs Meridian (a Rust server that also serves its React web app), Postgres for its records, ClickHouse for its history, each in its own container. The installer sets them all up.

## How it works

```
                     ┌───────────────────────┐
  browser ─────────▶ │  control plane        │  Meridian: Rust, React, Postgres,
  GitHub ──webhook─▶ │                       │  ClickHouse; holds every setting, schedules
                     └──────────┬────────────┘
          WireGuard mesh        │   every server holds a socket to the control plane
        ┌───────────────────────┼─────────────────────────┐
        ▼                       ▼                         ▼
 ┌──────────────┐      ┌──────────────┐          ┌──────────────┐
 │ builder      │      │ node 1       │   ...    │ node n       │
 │ BuildKit     │─push▶│ meridian-node│          │ meridian-node│
 │ Railpack     │ reg  │ proxy :8080  │          │ proxy :8080  │
 │ registry     │◀pull─│ ← cloudflared│          │ ← cloudflared│
 │              │      │ services     │          │ services     │
 └──────────────┘      └──────────────┘          └──────────────┘
```

- **Install:** one `install.sh` with three roles, `control`, `builder` and `node`, in any mix. A server joins with a one-time line from **Servers → Add server**, and gets a token of its own; a node also gets a container subnet.
- **Services:** a project groups services. A service is a GitHub repo and branch, or an image.
- **Builds:** `meridian-builder` on the builder builds each push with BuildKit: the repo's `Dockerfile` if it has one, otherwise a Railpack plan. Logs stream live. A newer commit replaces a queued build, and `[skip ci]` skips one.
- **Deploys:** a service is built once, then each node it runs on pulls the image from the builder's registry, and its `meridian-node` starts the new container beside the old one; `meridian-proxy` switches traffic once it's healthy. A service runs on one node by default, which Meridian picks on its first deploy; its Deploy settings can add more, to run a copy in each place. A service with a volume, such as a database, runs on one node only, and a deploy stops the old container before starting the new one. A new container has its health check timeout to pass, 60 s unless set, up to 10 minutes, and may have CPU and memory limits. A deployment is active once every node it targets has succeeded, and failed as soon as one fails.
- **Domains:** with `CLOUDFLARE_API_TOKEN` set under **Settings → Cloudflare**, a service is served on the domains you add to it, such as a client's, in any zone the token sees; the first is its public one. Every node runs a connector of one Cloudflare Tunnel beside its proxy, and each domain's DNS record points at that tunnel. A request can reach any node; that node's proxy serves its own copy of the service, and sends the request over the mesh to another node's copy when its own can't be reached or the service doesn't run there. Cloudflare serves HTTPS.
- **Changes:** saving a setting stages it. **Deploy** applies the staged changes, building only when the source or build changed. Rollback restores an earlier deployment exactly and pauses auto-deploy.
- **Board:** what needs attention first, in plain sentences; then services × servers, with each cell's drift state.

## Development

```bash
bin/setup        # installs the Rust tools and the web app's packages
bin/dev          # the app on :3000
bin/ci           # everything CI runs: format, clippy, lint, types and security
```

Report vulnerabilities as [SECURITY.md](SECURITY.md) describes.

## License

MIT. See [LICENSE](LICENSE). Icons are [Lucide](https://lucide.dev)'s, from `lucide-react` under the ISC licence.
