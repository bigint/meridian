# Lab

The lab runs `install.sh` on pretend VMs on your own machine, so you can try the installer, the mesh and a whole deploy without renting servers. Nothing in `lab/` is used in production.

Each pretend VM is a privileged Docker container with systemd as PID 1, built from `lab/install/Dockerfile` on Debian 12 or Ubuntu 24.04. The installer puts Docker in it, so every box has its own Docker daemon, its own WireGuard interface and its own systemd units, as on a real server.

## Before you start

- Docker that can run privileged containers with `--cgroupns=private` (Docker Desktop, OrbStack, kiri or Docker on Linux).
- `jq`, and Go for `script/lab-platform-e2e.sh`.
- For `script/lab-dev-servers.sh`, Meridian running with `bin/dev`. See [Development](../contributing/development.md).

## What is in lab/install

| File | What it is |
| --- | --- |
| `Dockerfile` | The box: systemd, dbus, curl, iproute2, ping and wireguard-tools, with an empty machine ID so each box makes its own. `BASE` picks `debian:12` or `ubuntu:24.04`. |
| `daemon.json` | The box's Docker settings: it trusts `meridian-install-registry:5000` over plain HTTP. The installer merges its own setting into it. |

The scripts build each image from this checkout, push it to a registry on the lab network, `meridian-install-registry` (`localhost:5557` from your machine), and point the installer at it with `MERIDIAN_IMAGES`. The boxes and the registry share one Docker network, `meridian-install`.

## script/lab-install-e2e.sh

Runs the installer on three boxes, end to end:

| Box | Base | Role |
| --- | --- | --- |
| `box-control` | Debian 12 | `control,builder` |
| `box-node-1` | Ubuntu 24.04 | `node` |
| `box-node-2` | Debian 12 | `node` |

It builds and pushes `meridian`, `meridian-agent`, `meridian-torii` and `meridian-kaji`, installs `box-control`, then joins the two nodes with a token from `meridian join-token` and the certificate's pin. It checks that:

1. Meridian answers on `https://` with the pinned certificate.
2. Every box's `wg0` lists the other two as peers.
3. A ping crosses the mesh.
4. Running the control install again keeps its identity.

It prints `install e2e: ok`, or `install e2e: FAIL:` and the reason, with each box's failed units and journal.

- `KEEP=1` leaves the boxes running. Without it they are removed on success.
- `SKIP_BUILD=1` reuses the images from the last run.
- `TIMEOUT` is how long each wait lasts, 180 seconds by default.

## script/lab-platform-e2e.sh

Deploys an app on the three boxes, the way you would. It runs `lab-install-e2e.sh` first with `KEEP=1`, then:

1. Builds `server/cmd/fake-github` and runs it on the lab network as `meridian-install-github`. It serves `acme/hello`, a Git repository with a two-file Node app and no Dockerfile.
2. Points Meridian at the fake GitHub, and does first run with the setup code.
3. Creates the GitHub App with the manifest flow against the fake GitHub.
4. Makes a project and a service from `acme/hello`, and waits until its first build, with Railpack, is active.
5. Checks the service's generated `sslip.io` domain on its node: Torii answers plain HTTP with `308`, and the container behind Torii's route answers the app's body. The lab can't get a Let's Encrypt certificate, so it reads the body from Torii's target, not over `https`.
6. Pushes a change. The fake GitHub sends the signed webhook, and the new body goes live.
7. Rolls back, and checks the old body is back and auto-deploy is paused.

It drives Meridian's HTTP API with `curl` from `box-node-1`, pinned to Meridian's certificate. It prints `platform e2e: ok`, or `platform e2e: FAIL:` and the reason.

- `REUSE=1` uses the boxes a `KEEP=1` run of `lab-install-e2e.sh` left running, instead of installing them again.
- `KEEP=1` leaves everything running at the end.
- `SKIP_BUILD=1` is passed on to `lab-install-e2e.sh`.
- `BUILD_TIMEOUT` is how long a build may take, 1200 seconds by default. `TIMEOUT` is every other wait, 300 seconds by default.

## script/lab-dev-servers.sh

Joins three boxes to the Meridian that `bin/dev` runs, so its pages have real servers to show and deploy to:

| Box | Base | Role |
| --- | --- | --- |
| `dev-builder` | Debian 12 | `builder` |
| `dev-node-1` | Ubuntu 24.04 | `node` |
| `dev-node-2` | Debian 12 | `node` |

Run `bin/dev` first. The script builds and pushes `meridian-agent`, `meridian-torii` and `meridian-kaji` from this checkout, makes a join token for each box with `meridian join-token` against `storage/dev`, and runs the installer in each box with `--join http://host.docker.internal:3000`. Then open `http://localhost:3000/servers`.

Running it again replaces the boxes. Remove the old ones from **Servers** first. `SKIP_BUILD=1` reuses the images from the last run.

## Clean up

The boxes are plain containers. To remove everything the scripts made:

```bash
docker rm -f -v box-control box-node-1 box-node-2 dev-builder dev-node-1 dev-node-2 meridian-install-github meridian-install-registry
docker volume rm meridian-install-github-state
docker network rm meridian-install
```

## How the lab differs from production

- The boxes are containers, not VMs: they share your machine's kernel, and run privileged so systemd, Docker and WireGuard work inside them.
- The boxes pull images over plain HTTP from the lab registry, not from GHCR.
- Meridian has no domain and no Let's Encrypt certificate. `lab-platform-e2e.sh` checks a service through Torii's target instead.
- `lab-platform-e2e.sh` talks to a fake GitHub on the lab network, not to GitHub.
