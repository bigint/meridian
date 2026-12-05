# Meridian

Meridian is an open-source platform you run on your own servers, like a self-hosted Railway. Connect a GitHub repo, and Meridian builds it and runs it on a domain of its own, with variables, live logs, staged changes and rollback.

A meridian is the line navigators measure every position against. Here that line is Meridian's own record of what should run.

## Install

On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server, VM or Proxmox LXC container, as root:

```bash
curl -fsSL https://raw.githubusercontent.com/bigint/meridian/main/install.sh | sh -s -- --role control,builder,node
```

That one server runs everything. The installer prints Meridian's URL and a setup code: open the URL, create your account, connect GitHub and Cloudflare under **Settings → GitHub** and **Settings → Cloudflare**, and add a service from a repo. To add servers, press **Add server** under **Servers** and run the line it shows on each one.

## Principles

1. **The database is the record.** Every project, service, setting, variable and deployment lives in Meridian's database, set in the UI. There is no file to write and no repository to keep in step. A deployment is an immutable snapshot of its image, settings and variables, so a rollback is exact.
2. **Builds happen on the builder.** A build never runs on the control plane or a node, so it can't slow Meridian or your services. A failed build leaves the previous deployment serving.
3. **Nodes pull, Meridian never connects in.** Every server connects out to Meridian over HTTPS, pinned to Meridian's own certificate, and to each other over a WireGuard mesh. Meridian holds no SSH key.
4. **Variables are encrypted at rest.** Only you, signed in, can read them. They never appear in logs, events or build output.
5. **Generic.** Any provider, any VM or LXC container. Nodes need no open ports: Cloudflare reaches them through tunnels.
6. **For one person.** One account, made at first run, does everything. There are no invites and no roles.
7. **One line to install.** The control server runs Meridian (a Rust server and a Next.js app), Postgres for its records, ClickHouse for its history and the proxy in front of them, each in its own container. The installer sets them all up.

## How it works

```
                     ┌───────────────────────┐
  browser ─────────▶ │  control plane        │  Meridian: Rust, Next.js, Postgres,
  GitHub ◀───poll─── │                       │  ClickHouse; holds every setting, schedules
                     └──────────┬────────────┘
             WireGuard mesh     │   every server polls the control plane
        ┌───────────────────────┼─────────────────────────┐
        ▼                       ▼                         ▼
 ┌──────────────┐      ┌──────────────┐          ┌──────────────┐
 │ builder      │      │ node 1       │   ...    │ node n       │
 │ BuildKit     │─push▶│ meridian-node│          │ meridian-node│
 │ Railpack     │ reg  │ proxy        │          │ proxy        │
 │ registry     │◀pull─│ services     │          │ services     │
 └──────────────┘      └──────────────┘          └──────────────┘
```

- **Install:** one `install.sh` with three roles, `control`, `builder` and `node`, in any mix. A server joins with a one-time line from **Servers → Add server**, and gets a mesh address and a token of its own.
- **Services:** a project groups services. A service is a GitHub repo and branch, or an image.
- **Builds:** `meridian-builder` on the builder builds each push with BuildKit: the repo's `Dockerfile` if it has one, otherwise a Railpack plan. Logs stream live. A newer commit replaces a queued build, and `[skip ci]` skips one.
- **Deploys:** Meridian places each service on a node, and `meridian-node` starts the new container beside the old one. `meridian-proxy` switches traffic once it's healthy.
- **Domains:** with `CLOUDFLARE_API_TOKEN` set under **Settings → Cloudflare**, a service is served on the domains you add to it, such as a client's, in any zone the token sees; the first is its public one. Every node runs a connector of one Cloudflare Tunnel beside its proxy, and each domain's DNS record points at that tunnel. A request can reach any node; the proxy sends it over the mesh to the node the service runs on. Cloudflare serves HTTPS.
- **Changes:** saving a setting stages it. **Deploy** applies the staged changes, building only when the source or build changed. Rollback restores an earlier deployment exactly and pauses auto-deploy.
- **Board:** what needs attention first, in plain sentences; then services × servers, with each cell's drift state.

## Development

```bash
bin/setup        # installs the Rust tools and the web app's packages
bin/dev          # the app on :3000
bin/ci           # everything CI runs: format, clippy, lint, types and security
```

Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md); report vulnerabilities as [SECURITY.md](SECURITY.md) describes.

## License

MIT. See [LICENSE](LICENSE). Icons are [Lucide](https://lucide.dev)'s, from `lucide-react` under the ISC licence.
