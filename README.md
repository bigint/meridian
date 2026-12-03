# Meridian

Meridian is an open-source platform you run on your own servers, like a self-hosted Railway. Connect a GitHub repo, and Meridian builds it and runs it on a domain of its own, with variables, live logs, staged changes and rollback.

A meridian is the line navigators measure every position against. Here that line is Meridian's own record of what should run.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/board-dark.png">
  <img alt="The board: what needs attention, in plain sentences, then every service on every server" src="docs/screenshots/board.png">
</picture>

## Install

On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server, VM or Proxmox LXC container, as root:

```bash
curl -fsSL https://raw.githubusercontent.com/bigint/meridian/main/install.sh | sh -s -- --role control,builder,node
```

That one server runs everything. The installer prints Meridian's URL and a setup code: open the URL, create your account, connect GitHub under **Settings → GitHub**, and add a service from a repo. To add servers, press **Add server** under **Servers** and run the line it shows on each one. The [quickstart](docs/quickstart.mdx) takes about ten minutes, and [Install](docs/install.mdx) covers separate servers.

## Principles

1. **The database is the record.** Every project, service, setting, variable and deployment lives in Meridian's database, set in the UI. There is no file to write and no repository to keep in step. A deployment is an immutable snapshot of its image, settings and variables, so a rollback is exact.
2. **Builds happen on the builder.** A build never runs on the control plane or a node, so it can't slow Meridian or your services. A failed build leaves the previous deployment serving.
3. **Nodes pull, Meridian never connects in.** Every server connects out to Meridian over HTTPS, pinned to Meridian's own certificate, and to each other over a WireGuard mesh. Meridian holds no SSH key.
4. **Variables are encrypted at rest.** Signed-in people can read them. They never appear in logs, events or build output.
5. **Generic.** Any provider, any VM or LXC container. Generated domains need no DNS.
6. **For one team.** Everyone signs in as themselves, with no roles. One install serves one team that trusts each other.
7. **Small.** Meridian itself is one container: a Go server, a Next.js app and SQLite.

## How it works

```
                     ┌───────────────────────┐
  browser ─────────▶ │  control plane        │  Meridian: Go, Next.js, SQLite
  GitHub ──webhook─▶ │                       │  holds every setting, schedules
                     └──────────┬────────────┘
             WireGuard mesh     │   every server polls the control plane
        ┌───────────────────────┼─────────────────────────┐
        ▼                       ▼                         ▼
 ┌──────────────┐      ┌──────────────┐          ┌──────────────┐
 │ builder      │      │ node 1       │   ...    │ node n       │
 │ BuildKit     │─push▶│ kaji node    │          │ kaji node    │
 │ Railpack     │ reg  │ Torii :80/443│          │ Torii        │
 │ registry     │◀pull─│ services     │          │ services     │
 └──────────────┘      └──────────────┘          └──────────────┘
```

- **Install:** one `install.sh` with three roles, `control`, `builder` and `node`, in any mix. A server joins with a one-time line from **Servers → Add server**, and gets a mesh address and a token of its own.
- **Services:** a project groups services. A service is a GitHub repo and branch, or an image.
- **Builds:** `kaji build` on the builder builds each push with BuildKit: the repo's `Dockerfile` if it has one, otherwise a Railpack plan. Logs stream live. A newer commit replaces a queued build, and `[skip ci]` skips one.
- **Deploys:** Meridian places each service on a node, and `kaji node` starts the new container beside the old one. Torii switches traffic once it's healthy.
- **Domains:** every service gets `<service>-<project>-<4 hex>.<node IP>.sslip.io`, with a Let's Encrypt certificate.
- **Changes:** saving a setting stages it. **Deploy** applies the staged changes, building only when the source or build changed. Rollback restores an earlier deployment exactly and pauses auto-deploy.
- **Board:** what needs attention first, in plain sentences; then services × servers, with each cell's drift state.

## Documentation

The documentation is a [Mintlify](https://mintlify.com) site in [`docs/`](docs), served at meridian.yoginth.com. Preview it with `bin/docs` (needs Node 20.17 or later). Good places to start:

- [Quickstart](docs/quickstart.mdx) and [Install](docs/install.mdx)
- [How it works](docs/concepts/how-it-works.mdx)
- Guides: [services](docs/guides/services.mdx) and [servers](docs/guides/servers.mdx)
- Reference: [the install script](docs/reference/install-script.mdx), [environment variables](docs/reference/environment.mdx) and [the GitHub App](docs/reference/github-app.mdx)
- Operate: [security](docs/operate/security.mdx), [backups](docs/operate/backups.mdx) and [upgrading](docs/operate/upgrading.mdx)

For working on Meridian itself: [development](contributing/development.md), [architecture](contributing/architecture.md), [decisions](contributing/decisions.md), [design](contributing/design.md) and the [local lab](lab/README.md).

## Development

```bash
bin/setup        # installs the Go modules and the web app's packages
bin/dev          # the app on :3000
bin/ci           # everything CI runs: lint, security, Go and web tests
```

See [CONTRIBUTING.md](CONTRIBUTING.md). Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md); report vulnerabilities as [SECURITY.md](SECURITY.md) describes.

## License

MIT. See [LICENSE](LICENSE). Icons are [Lucide](https://lucide.dev)'s, from `lucide-react` under the ISC licence.
