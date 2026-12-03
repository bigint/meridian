# Lab

> **The installer lab is the current one.** `script/lab-install-e2e.sh` boots three systemd containers (`lab/install/`) and runs `install.sh` on them: a control plane and builder, and two nodes on the WireGuard mesh. `script/lab-platform-e2e.sh` deploys an app on top of them. The rest of this page describes the v0.x lab, which deployed through an infra repository and a CI runner, models Meridian no longer has.

The lab is a local fleet for trying Meridian against real Kaji deploys. It runs inside Docker (kiri, Docker Desktop, OrbStack or any other), and `bin/lab` drives it. Nothing in `lab/` is used in production.

```mermaid
flowchart TB
  dev["Meridian: bin/dev on port 3000"]
  gh[("GitHub: your test infra repository")]
  subgraph lab ["Docker network meridian-lab"]
    runner["runner: Actions runner with Kaji"]
    servers["Six servers: sshd and their own Docker"]
    registry[("registry")]
  end
  dev -- "commits" --> gh
  gh -- "a job for the runner" --> runner
  runner -- "kaji deploy over SSH" --> servers
  servers -- "pull images" --> registry
  servers -- "agent snapshots and /cable" --> dev
```

## What runs in the lab

`lab/compose.yml` starts these containers on a Docker network called `meridian-lab`:

- **Six servers**, named like AWS availability zones. Each one is a `docker:29-dind` container that runs `sshd` and its own Docker daemon, so Kaji deploys to it exactly as it would to a VM. Each keeps a machine ID of its own and trusts the lab's SSH key.
- **`registry`**: a private image registry. It is `registry:5000` inside the lab and `localhost:5555` from your machine, with the user `lab` and a generated password.
- **`open-registry`**: a second registry with no password, `open-registry:5000` inside the lab and `localhost:5556` from your machine. It holds only the Torii image: Kaji pulls Torii without registry credentials, as it would from its public home on GHCR.
- **`build-ssh`**: started by `bin/lab build-server` only. It forwards `127.0.0.1:2222` on your machine to the build server's `sshd` (`aps2-az1-node-02:22`), since the servers publish no SSH port and Meridian dials the build server from your machine.
- **`runner`**: a GitHub Actions self-hosted runner, registered on your test infra repository with the labels `self-hosted` and `meridian-lab`. It has Kaji, built from `kaji/` in this repository, and sits on the lab network, so the Meridian deploy workflow can run `kaji deploy` against the servers. A development build of Meridian writes a workflow that wants the `latest` Kaji, so the workflow uses the runner's own Kaji and downloads nothing. A workflow from a release downloads that release's Kaji.

The places are pretend, for the map. `bin/lab agents` reports them as the agent labels `region`, `city`, `lat` and `lng`, with `provider=lab`. They are set in `FLEET` at the top of `bin/lab`.

| Server | `region` | `city` | `lat`, `lng` |
| --- | --- | --- | --- |
| `aps2-az1-node-01` | `ap-south-2` | Bangalore | `12.97`, `77.59` |
| `aps2-az1-node-02` | `ap-south-2` | Bangalore | `12.98`, `77.6` |
| `apse1-az1-node-01` | `ap-southeast-1` | Singapore | `1.35`, `103.82` |
| `use1-az1-node-01` | `us-east-1` | New York | `40.71`, `-74.01` |
| `euc1-az1-node-01` | `eu-central-1` | Frankfurt | `50.11`, `8.68` |
| `apse2-az1-node-01` | `ap-southeast-2` | Sydney | `-33.87`, `151.21` |

### The apps

The lab deploys the six real bigint sites: `yoginth-com`, `asiafibernet-com`, `nailbykyro-com`, `asiagigafibernet-com`, `occasions` and `pckumar-in`. Each version is a public, files-only image at `ghcr.io/bigint/<site>:<commit>`. `bin/lab push` wraps it in nginx (`lab/site/`), the way `bigint/infra` serves it in production, and pushes it to the lab registry as `bigint/<site>:<7-character commit>`. The nginx image listens on port `3000` and answers `/up` for Torii.

Their Kaji configs live in `bigint/meridian-infra-test`, with the real hostnames. To try one, open a shell on a server and ask Torii for it:

```bash
bin/lab ssh use1-az1-node-01
curl -H 'Host: yoginth.com' http://localhost/
```

### Umami

The lab also runs Umami, a web analytics app, with its database split across regions. Postgres writes go to the primary in Bangalore (`aps2-az1-node-01`). A streaming replica in Singapore (`apse1-az1-node-01`) serves the Singapore server's reads through Umami's `DATABASE_REPLICA_URL`. Umami runs on the three tunnel servers, at `https://umami.yoginth.net`, through the Cloudflare Tunnel `meridian-lab`.

`bin/lab push umami VERSION` takes a release tag from `ghcr.io/umami-software/umami`, labels it (`lab/umami/`) and pushes it to the lab registry. It also pushes the database image, `lab/umami-db:17`: Postgres with the primary's replication setup and the replicas' start script built in (`lab/umami-db/`), since Kaji mounts no files from the infra repository. Each region is a role of its own in `deploy/umami.yml`, so it can have its own database URLs.

## Before you start

- Docker, with room for six nested Docker daemons.
- The GitHub CLI, `gh`, signed in as someone who can administer the test infra repository. `bin/lab` uses it to register the runner and set secrets.
- `curl`, `jq`, `openssl` and `ssh-keygen`.
- A test infra repository you own, with configs like `bigint/meridian-infra-test`. In the commands below it is `owner/infra-repo`.
- Meridian running locally. See [Development](../contributing/development.md).

## Run a deploy end to end

### 1. Start Meridian

```bash
GITHUB_TOKEN=github_pat_… bin/dev
```

### 2. Start the lab

```bash
bin/lab up owner/infra-repo
```

This generates the lab's secrets, builds and starts the registry and the six servers, then registers the runner on `owner/infra-repo` and starts it.

### 3. Give the infra repository its secrets

```bash
bin/lab secrets owner/infra-repo
```

This sets `REGISTRY_PASSWORD`, `KAJI_SSH_KEY`, `UMAMI_POSTGRES_PASSWORD`, `UMAMI_REPLICATION_PASSWORD`, `UMAMI_APP_SECRET` and Umami's database URLs (`UMAMI_DATABASE_URL`, `UMAMI_DATABASE_URL_LOCAL` and one `UMAMI_DATABASE_REPLICA_URL…` per replica, made from the Postgres password) as repository secrets, and `CLOUDFLARE_TUNNEL_TOKEN` if `lab/.secrets/cloudflare_tunnel_token` holds one. It sets only the ones the repository lacks, so it never replaces a secret set elsewhere. A repository the lab used before Kaji may still hold `KAMAL_REGISTRY_PASSWORD` and `KAMAL_SSH_PRIVATE_KEY`. Nothing reads them now, so delete them under **Settings → Secrets and variables → Actions**.

### 4. Send the deploy workflow to the lab runner

The deploy workflow runs on `ubuntu-latest` unless the repository variable `MERIDIAN_RUNS_ON` names another runner. GitHub's runners can't reach the lab, so point it at the lab runner's label:

```bash
gh variable set MERIDIAN_RUNS_ON --body meridian-lab --repo owner/infra-repo
```

### 5. Push images to the lab registry

```bash
bin/lab push all
bin/lab versions occasions
bin/lab push occasions 6c45ebf
```

`push all` pushes the newest version of every site. `versions` lists a site's versions, oldest first. Push an older one to have something to deploy or roll back to.

### 6. Add the project in Meridian

Add `owner/infra-repo` on **Projects**, then press **Add CI workflow** on its page if the repository has no `.github/workflows/meridian-deploy.yml` yet. 

### 7. Start the agents

```bash
bin/lab agents
```

This builds `meridian-agent` from `agent/`, pushes it to the lab registry, and runs it on every server. Each server gets a new per-server token labelled with its name, and an older token with that label is deleted. The agents report every 5 seconds, tail logs (`MERIDIAN_LOGS=1`), and carry the labels from the table above plus `provider=lab`. They reach Meridian at `http://host.docker.internal:3000`; set `MERIDIAN_URL` to change that.

The board fills in within a few seconds.

### 8. Deploy

Open an app's page, pick a version and press **Deploy**. Meridian commits the version file, the runner picks up the workflow, and Kaji deploys to the lab servers. 

### Boot the Umami databases

Kaji's accessories aren't started by the deploy workflow. Start the databases once, primary first, with Kaji run from inside the lab:

```bash
bin/lab kaji owner/infra-repo accessory up db -c deploy/umami.yml
for r in db-replica db-replica-sydney db-replica-frankfurt db-replica-newyork; do
  bin/lab kaji owner/infra-repo accessory up "$r" -c deploy/umami.yml
done
```

Then log in to Umami as `admin` with the password `umami`, and change the password.

## Deploy with Kaji

Kaji is Meridian's own deployer, and Torii its proxy. `bin/lab kaji` tries them against the lab without GitHub:

```bash
bin/lab kaji
```

It starts the registries and the servers (never the runner), then:

1. Builds the test app in `lab/kaji/app`, a busybox web server on port `3000`, and pushes it to the lab registry three times as `lab/shop`: `a` and `b` answer `/` with `A` and `B`, and `broken` has no `/up`, so it fails its health check.
2. Builds the Torii image from `torii/` and pushes it to `open-registry` as `meridian-torii:lab`.
3. Builds a static Linux `kaji` into `lab/kaji/.bin/`, which is git-ignored.
4. Runs `script/kaji-smoke.sh`.

The smoke deploys `lab/kaji/shop.yml`: the app `shop`, one `web` role on `use1-az1-node-01` and `euc1-az1-node-01`, routed by Torii for `shop.lab.test` over plain HTTP. It deploys `a`, then sends requests through `use1-az1-node-01`'s Torii without pause while it deploys `b`. It passes only if every response is `200` and the last ones come from `b`. Then it deploys `broken`, expects `kaji` to exit `1`, and checks that `b` still answers. Last, it lists the containers on `use1-az1-node-01` with their `service`, `role` and `destination` labels, and checks they follow the names and labels the agent reads: `<service>-<role>[-<destination>]-<version>`, and no `service` label on `torii`. It prints `PASS` or `FAIL:` and the reason.

The servers publish no SSH port, so the smoke runs `kaji` in a throwaway `alpine` container on the lab network, with the repository mounted read-only and the lab's SSH key in `KAJI_SSH_KEY`. Run `script/kaji-smoke.sh` again on its own once `bin/lab kaji` has built everything.

## Deploy with kaji node

A project in `nodes` mode deploys without CI: `kaji node` runs on each server, asks Meridian what that server should run (`GET /agent/desired`), deploys it on the server's own Docker, and reports back. See [the phase 1 spec](../contributing/specs/2026-12-02-platform-phase-1-design.md).

```bash
GITHUB_TOKEN=github_pat_… bin/dev
bin/lab up owner/infra-repo
bin/lab agents
bin/lab nodes
script/lab-nodes-e2e.sh
```

`bin/dev` sets a development `MERIDIAN_SECRETS_KEY`, which a `nodes` project needs to keep its secret values. `bin/lab nodes`:

1. Builds `kaji/Dockerfile` and pushes it to the open registry as `meridian-kaji:lab`, and pushes Torii as `meridian-torii:lab`.
2. Builds the test app in `lab/kaji/hello`, a busybox web server on port `3000` whose `/` answers its version and the value of `HELLO_SECRET`, and pushes it to the open registry as `lab/hello:v1` and `:v2`.
3. Runs `kaji node` on every server as the container `kaji-node`, with the token of the agent beside it (so run `bin/lab agents` first: a node needs a per-server token that the agent's snapshots have bound to the server), `KAJI_TORII_IMAGE=open-registry:5000/meridian-torii:lab`, the Docker socket, the server's `/etc/hostname`, and a volume for its state.

`script/lab-nodes-e2e.sh` checks it end to end. It drives Meridian through its HTTP API, signed in with `lab/.secrets/meridian_test_email` and `meridian_test_password` (or `MERIDIAN_EMAIL` and `MERIDIAN_PASSWORD`), and the test infra repository (`LAB_REPO`, `bigint/meridian-infra-test` by default) through `gh`:

1. Switches the repository's project to `nodes`.
2. Commits `lab/kaji/hello.yml` as `deploy/hello.yml`: the `image` app `hello` on `use1-az1-node-01` and `euc1-az1-node-01`, routed for `hello.lab`.
3. Sets `HELLO_SECRET`, deploys `v1`, then `v2`, and each time waits up to 180 s until the deploy succeeded and both servers report `succeeded` in the app's `units`, then checks both serve `200` with the version and the secret.
4. Rotates `HELLO_SECRET`, redeploys, and checks the new value is served.
5. Deletes `deploy/hello.yml` and its version file, and waits until Meridian has no `hello`, its `unit_reports` rows are gone, and neither server has a `hello` container.
6. Puts the project back in the mode it had.

It prints `nodes e2e: ok`, or `nodes e2e: FAIL:` and the first check that failed. While the project is in `nodes` mode, the deploy workflow still runs on each version commit; for `hello` it fails at once, since the repository has no `HELLO_SECRET`.

## Build on the build server

In a `nodes` project, Meridian can build an app's image itself: on each sync it reads the head of the app's source repo, builds that commit's root `Dockerfile` on the one server with the `build` role, over SSH with its own key, pushes the image to the config's registry, and commits the tag to the version file. The nodes then deploy it as above. See [the phase 2 spec](../contributing/specs/2026-12-03-platform-phase-2-design.md).

```bash
GITHUB_TOKEN=github_pat_… bin/dev
bin/lab up owner/infra-repo
bin/lab agents
bin/lab nodes
bin/lab build-server
script/lab-build-e2e.sh
```

`bin/lab build-server` signs in to Meridian's API as `script/lab-nodes-e2e.sh` does, then:

1. Gives every lab server but `aps2-az1-node-02` the `node` role.
2. Reads Meridian's build key (`GET /api/build-key`, which needs `MERIDIAN_SECRETS_KEY`, as `bin/dev` sets) and adds it to `aps2-az1-node-02`'s `/root/.ssh/authorized_keys`. A restart of that server drops it, since its entrypoint copies the lab's keys in afresh: run `bin/lab build-server` again.
3. Starts `build-ssh` and waits until `sshd` answers at `127.0.0.1:2222`.
4. Gives `aps2-az1-node-02` the `build` role, reached at `root@127.0.0.1:2222`. Meridian pins its host key on the first build.

Set `BUILD_SSH_ADDRESS` (and `BUILD_SSH_PORT`, `2222` by default) when Meridian reaches the build server some other way, such as `aps2-az1-node-02` and `22` from inside the lab network; `build-ssh` is then not started.

The build server builds with its own Docker and pushes to `registry:5000`, which it trusts over plain HTTP like every server, with the registry password Meridian sends with the push.

`script/lab-build-e2e.sh` checks it end to end, signed in and pointed at the test infra repository as `script/lab-nodes-e2e.sh` is:

1. Switches the repository's project to `nodes` and sets the project secret `REGISTRY_PASSWORD` to the lab registry's password.
2. Commits `lab/kaji/hello/Dockerfile` as the repository's root `Dockerfile`, and `lab/kaji/hello-build.yml` as `deploy/hello.yml`: the `image` app `hello` with `meridian.source` set to the repository, `hosts: ["*"]`, and its image `registry:5000/lab/hello`.
3. Turns Build on push and Deploy on push on.
4. Waits until the head commit's build is `pushed`, every node reports `succeeded` at its tag, and every node answers `200` for `Host: hello.lab`. Meridian's own commit of that tag to `deploy/hello.version` carries `[skip ci]`, so it is not built: the newest build stays the head commit's.
5. Pushes a change (`build-e2e.txt`) and checks it is built and deployed the same way, so there is a release to roll back from.
6. Rolls back once, checks the version file holds the first build's tag and Deploy on push is off and paused by the roll back, and waits until every node runs that tag.
7. Pushes another change, waits until its build is `pushed`, and checks nothing redeployed: the version file, the app's newest deploy and every node stay at the rolled-back version.
8. Turns Build on push off, deletes what it committed, and waits until Meridian has no `hello` and no node has a `hello` container.
9. Puts the project back in the mode it had.

It prints `build e2e: ok`, or `build e2e: FAIL:` and the first check that failed. Each wait gives up after `TIMEOUT` seconds, 300 by default. `KEEP=1` stops after step 7 and leaves `hello` running on every node, with the project in `nodes` mode.

Here the source repo is the infra repository itself, so Meridian's own commits to `deploy/hello.version` land on the branch it builds from. Meridian builds the newest commit whose message lacks `[skip ci]`, and its own version commits carry it, so they are never built.

## Commands

| Command | What it does |
| --- | --- |
| `bin/lab up owner/infra-repo` | Generates secrets, builds and starts the registry and servers, and registers and starts the runner. |
| `bin/lab push SITE\|all [VERSION]` | Pushes a site's version (a commit SHA prefix, the newest if left out), or the newest of every site. |
| `bin/lab push umami VERSION` | Pushes an Umami release tag. |
| `bin/lab versions SITE` | Lists a site's versions as 7-character SHAs, oldest first. |
| `bin/lab agents` | Builds and pushes the agent, then runs it on every server with a fresh token. |
| `bin/lab nodes` | Builds and pushes Kaji, Torii and the hello app, then runs `kaji node` on every server with its agent's token. |
| `bin/lab build-server` | Gives every server but `aps2-az1-node-02` the `node` role, installs Meridian's build key on `aps2-az1-node-02`, starts `build-ssh`, and gives it the `build` role. |
| `bin/lab secrets owner/infra-repo` | Sets the repository secrets the infra repository needs, only the missing ones. |
| `bin/lab kaji owner/infra-repo ARGS…` | Runs Kaji in the runner image on the lab network, against a fresh shallow clone of the repository. Use it for what the workflow doesn't do, such as `accessory up`. |
| `bin/lab kaji` | Starts the registries and servers, pushes a test app and Torii, and runs the Kaji smoke. |
| `bin/lab ssh [server]` | Opens a shell on a server, `apse1-az1-node-01` by default. |
| `bin/lab status` | Lists the lab's containers, then what runs on each server. |
| `bin/lab down` | Stops and removes the lab's containers and their volumes. |
| `bin/lab help` | Lists the commands. |

`bin/lab down` removes the servers and the registry with everything in them, so the next `bin/lab up` starts with empty servers, new machine IDs and an empty registry. Run `bin/lab push` and `bin/lab agents` again afterwards. The secrets in `lab/.secrets/` stay.

## Secrets

`bin/lab` generates the lab's secrets in `lab/.secrets/`, which is git-ignored:

| File | What it is |
| --- | --- |
| `id_ed25519`, `id_ed25519.pub`, `authorized_keys` | The SSH key Kaji uses to reach the servers |
| `registry_password`, `htpasswd` | The registry user `lab`'s password |
| `umami_postgres_password`, `umami_replication_password`, `umami_app_secret` | Umami's database, replication and app secrets |
| `umami_database_url*`, `umami_database_replica_url*` | Umami's database URLs, written again from the Postgres password every time |
| `cloudflare_tunnel_token` | Not generated. Put the tunnel's token here for `bin/lab secrets` and `bin/lab kaji owner/infra-repo` to pass on. |

Each file is made only if it is missing, so running a command again keeps the secrets you have. A new `registry_password` gets a new `htpasswd` to match.

## How the lab differs from production

- The lab agent mounts the Docker socket directly, read-only, and runs as root. In production the agent reads Docker through a socket proxy on its own network. See [Servers](../docs/guides/servers.mdx).
- The lab agent reports every 5 seconds instead of 15.
- The servers trust the registries over plain HTTP (`--insecure-registry registry:5000` and `open-registry:5000`).
- Meridian reaches the build server through `build-ssh`, a forwarder on your machine's `127.0.0.1:2222`, not at an address of its own.
- The servers' `sshd` allows forwarding (`AllowTcpForwarding yes`), which Alpine turns off by default: Kaji reaches Docker by forwarding its socket over SSH.
