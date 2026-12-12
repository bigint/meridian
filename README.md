# Meridian

Meridian is an open-source platform you run on your own servers, like a self-hosted Railway. Connect a GitHub repo, and Meridian builds it and runs it on a domain of its own, with variables, live logs, staged changes and rollback.

A meridian is the line navigators measure every position against. Here that line is Meridian's own record of what should run.

## Install

On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server, VM or LXC container, as root:

```bash
curl -fsSL https://github.com/bigint/meridian/releases/latest/download/install.sh | sh -s -- control --url https://meridian.example.com
```

`--url` is the HTTPS address you put in front of Meridian, which listens on the control server's `127.0.0.1:80`: a [Cloudflare Tunnel](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/) or another proxy on that server. People, the other servers and GitHub reach it there.

That one server runs everything. To keep builds or apps off it, add `--no-builder` or `--no-node` the first time. The installer prints Meridian's URL and a setup code: open the URL, create your account, connect GitHub and Cloudflare under **Settings → GitHub** and **Settings → Cloudflare**, and add a service from a repo. To add servers, put them all on a private network first, as below, then press **Add server** under **Servers**, pick the server's roles, and run the line it shows on each one, `install.sh join` with a one-time token, adding `--private-address`.

The line installs the latest release, with the images that release built; add `--version` and a tag, such as `--version v1.2.3`, for another.

Add `--labels` to give a server a place on the map and labels to filter by, such as `--labels lat=52.37,lng=4.9,provider=hetzner`. The installer remembers them, and `--labels ''` clears them.

## Private network

A fleet of more than one server needs a WireGuard network of yours: [Tailscale](https://tailscale.com), or [NetBird](https://netbird.io) to self-host it. Meridian doesn't manage it. It encrypts the traffic between servers and ties each address to a machine, which Meridian's isolation relies on. A server on its own needs none. A fleet can't run over the public internet alone: containers on different servers reach each other at private addresses, which only such a network routes.

1. Put every server on it.
2. Install each one with `--private-address` and its address there, such as `--private-address 100.64.0.2`. Addresses in `10.0.0.0/8` are refused: containers use that range. The installer remembers the address. Run the first server's line again with it before you add a second.
3. Route each node's container subnet, which the installer prints, to that node without SNAT, and accept the routes on every server:
   - **Tailscale:** on the node, `tailscale up --advertise-routes=<subnet> --snat-subnet-routes=false --accept-routes`, then approve the route in the admin console.
   - **NetBird:** add a network route for the subnet with the node as its routing peer, masquerade off.

Only servers reach a server's registry. Other machines on the network, such as your laptop, reach the servers but not the containers.

## Upgrade

Upgrade the control server first: run the new release's installer with no command, only `--version` and the new release's tag. A server remembers its roles and settings.

```bash
curl -fsSL https://github.com/bigint/meridian/releases/download/v1.2.3/install.sh | sh -s -- --version v1.2.3
```

Servers don't update themselves. Every other server then shows as **Behind** under **Servers**, with what to run on it: the same line. A server keeps its identity, and the images it was installed from, when you run it, and stays on the release it last installed until you do.

## Principles

1. **The database is the record.** Every project, service, setting, variable and deployment lives in Meridian's database, set in the UI. There is no file to write and no repository to keep in step. A deployment is an immutable snapshot of its image, settings and variables, so a rollback is exact.
2. **Builds happen on the builder.** A build runs only on a server with the `builder` role, in BuildKit on a network of its own. Give that role to a server of its own and builds can't slow Meridian or your services; the one-server install above shares it with the control plane and the node. A failed build leaves the previous deployment serving.
3. **Nodes pull, Meridian never connects in.** Every server connects out to Meridian over HTTPS, and to the others over your private network. Meridian holds no SSH key.
4. **Your network, not Meridian's.** The servers share a WireGuard network you provide, Tailscale or NetBird. They reach each other at their private addresses, and each node's containers at their own addresses through that node. Containers never reach a server's own address.
5. **Variables are encrypted at rest.** In the app, only you, signed in, can read them. Meridian's own logs and events never hold them, and the build log hides their values; what a build or an app prints is kept as printed.
6. **Generic.** Any provider, any VM or LXC container. Nodes need no inbound HTTP or HTTPS: Cloudflare reaches them through the tunnel.
7. **For one person.** One account, made at first run, does everything. There are no invites and no roles.
8. **One line to install.** The control server runs Meridian (a Rust server that also serves its React web app), Postgres for its records, ClickHouse for its history, each in its own container. The installer sets them all up.

## How it works

```
                     ┌───────────────────────┐
  browser ─────────▶ │  control plane        │  Meridian: Rust, React, Postgres,
  GitHub ──webhook─▶ │                       │  ClickHouse; holds every setting, schedules
                     └──────────┬────────────┘
        private network         │   every server holds a socket to the control plane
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

- **Install:** one `install.sh` with two commands: `control` sets up the first server, and `join` adds the others. A server has three roles, `control`, `builder` and `node`, in any mix. A server joins with a one-time line from **Servers → Add server**, whose token holds its roles, and gets a token of its own; a node also gets a container subnet.
- **Services:** a project groups services. A service is a GitHub repo and branch, or an image.
- **Builds:** `meridian-builder` on the builder builds each push with BuildKit: the repo's `Dockerfile` if it has one, otherwise a Railpack plan. Logs stream live. A newer commit replaces a queued build, and `[skip ci]` skips one.
- **Deploys:** a service is built once, then each node it runs on pulls the image from the builder's registry, and its `meridian-node` starts the new container beside the old one; `meridian-proxy` switches traffic once it's healthy. A service runs on one node by default, which Meridian picks on its first deploy; its Deploy settings can add more, to run a copy in each place. A service with a volume, such as a database, runs on one node only, and a deploy stops the old container before starting the new one. A new container has its health check timeout to pass, 60 s unless set, up to 10 minutes, and may have CPU and memory limits. A deployment is active once every node it targets has succeeded, and failed as soon as one fails.
- **Domains:** with `CLOUDFLARE_API_TOKEN` set under **Settings → Cloudflare**, a service is served on the domains you add to it, such as a client's, in any zone the token sees; the first is its public one. The fleet has one Cloudflare Tunnel, and each domain's DNS record points at it. Its connector runs beside the proxy on up to 25 edge nodes, spread across regions; a node is an edge node until you turn that off in its settings. Every server is in one of Meridian's built-in regions: the nearest to its `lat` and `lng` labels, or the one picked in its **Location** settings. A request can reach any edge node that runs a connector; that node's proxy serves its own copy of the service, and sends the request over the private network to another node's copy when its own can't be reached or the service doesn't run there. Cloudflare serves HTTPS.
- **Changes:** saving a setting stages it. **Deploy changes** applies them, building again only when the source, the build or a repo service's variables changed. Rollback restores an earlier deployment exactly and pauses auto-deploy.
- **Overview:** what needs attention, in plain sentences, such as a copy that isn't running where Meridian placed it.

## Development

```bash
bin/setup        # installs the Rust tools and the web app's packages
bin/dev          # the app on :3000
bin/ci           # everything CI runs: format, clippy, lint, types and security
```

Report vulnerabilities as [SECURITY.md](SECURITY.md) describes.

## License

MIT. See [LICENSE](LICENSE). Icons are [Lucide](https://lucide.dev)'s, from `lucide-react` under the ISC licence.
