<div align="center">
  <a href="https://meridian.yoginth.com">
    <img src="docs/public/icon.svg" alt="Meridian" width="72" height="72">
  </a>
  <h1>Meridian</h1>
  <p><strong>Your own Railway.</strong> Build every push from GitHub and run it on servers you own.</p>
  <p>
    <a href="https://github.com/bigint/meridian/actions/workflows/ci.yml"><img src="https://github.com/bigint/meridian/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
    <a href="https://github.com/bigint/meridian/releases/latest"><img src="https://img.shields.io/github/v/release/bigint/meridian?label=release" alt="Latest release"></a>
    <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT license"></a>
  </p>
  <p>
    <a href="https://meridian.yoginth.com/docs"><strong>Docs</strong></a> ·
    <a href="https://meridian.yoginth.com/docs/quickstart">Quickstart</a> ·
    <a href="https://meridian.yoginth.com/docs/concepts">Concepts</a> ·
    <a href="https://github.com/bigint/meridian/releases">Releases</a>
  </p>
</div>

<a href="https://meridian.yoginth.com">
  <img src="docs/public/og.png" alt="Meridian: servers across the world map">
</a>

## What it does

Meridian is an open-source platform you run on your own servers. Connect a GitHub repo, and Meridian builds it and runs it on a domain of its own, on one server or a fleet across regions.

- **Builds** every push with BuildKit, from a Dockerfile or a Railpack plan.
- **Deploys** a new copy beside the old one, switches once it's healthy, and rolls back exactly.
- **Domains** over HTTPS through a Cloudflare Tunnel.
- **Private networking**: services in a project reach each other at `<service>.meridian.internal`.
- **Volumes**, variables encrypted at rest, live logs, metrics and every request.
- **A world map** of your servers, grouped by region.

## Install

On a fresh Ubuntu 22.04/24.04 or Debian 12/13 server, as root:

```bash
curl -fsSL https://github.com/bigint/meridian/releases/latest/download/install.sh | sh -s -- control --url https://meridian.example.com
```

Open the URL it prints, create your account and add a service. The [Quickstart](https://meridian.yoginth.com/docs/quickstart) walks through it, and [Self-host](https://meridian.yoginth.com/docs/self-host/install) covers more servers, the private network and upgrades.

## Development

```bash
bin/setup        # installs the Rust tools and the web app's packages
bin/dev          # the app on :3000
bin/ci           # everything CI runs: format, clippy, lint, types and security
```

The docs site lives in [`docs/`](docs).

## Security

Report vulnerabilities as [SECURITY.md](SECURITY.md) describes.

## License

MIT. See [LICENSE](LICENSE). Icons are [Lucide](https://lucide.dev)'s, under the ISC licence.
