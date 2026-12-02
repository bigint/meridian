# Platform phase 2: one build server, every app on every node

Status: approved by the operator, 2026-12-03. Follows [phase 1](2026-12-02-platform-phase-1-design.md).

## Why

Meridian is growing toward a Railway-style platform, and the next step is putting real users on it. Phase 1 lets nodes deploy an image without CI. Two gaps remain before an app can go from a push to live traffic with nothing else in between:

- **Someone still has to build the image.** Today the app repo's own CI builds and pushes it, or the operator brings a ready-made one.
- **Traffic can't reach an app on any node.** Cloudflare Tunnel sends each request to the connector nearest to it, so every server with a connector must run every app, or Torii answers 404.

Phase 2 closes both in the simplest way that works for one operator. It builds the way Kamal did in the Rails era: Docker on one remote builder over SSH, a push to a registry, then the servers pull. And every node runs every app.

## Goals

- A push to an app's source repo becomes a live deploy on every node, with no CI.
- One build server builds every image. Nothing of Meridian's runs on it: it is Docker, reached over SSH.
- Every node runs every app of a nodes project, plus a `cloudflared` connector, so any node can answer any request Cloudflare sends it.
- Git stays the record: a build ends in a commit to the app's version file, and the nodes deploy from that as in phase 1.

## Non-goals

- Placement by region or replica counts. Every app runs everywhere.
- More than one build server, build caching across servers, or build queues with priorities.
- A registry Meridian runs. Images go to the registry the app's config already names.
- Edge servers, certificates or GeoDNS. Cloudflare is the edge, and Meridian runs only nodes.
- Builds for `ci` projects. Their CI keeps building.

## Anti-goals

- **A build that breaks Meridian.** A failed, slow or huge build must not stop Meridian serving pages, syncing or answering nodes.
- **A half-built release going live.** The version file changes only after the image is in the registry.
- **A database copied to every node.** Accessories stay on the servers their config names. A Postgres on every node would be several unrelated databases.

## Approaches

1. **Kamal-style builds over SSH (chosen).** When Meridian sees a new commit to an app's source repo, it builds on the build server's Docker over SSH, pushes to the registry, and commits the tag to the version file. The build server runs nothing of ours, and Kaji already speaks Docker over SSH. The cost: Meridian holds an SSH key to the build server, and builds run inside Meridian's process, waiting on the remote Docker.
2. **A build agent that polls Meridian (`kaji build`).** This mirrors `kaji node`: outbound only, no SSH. It's one more agent to write, ship and run. It was set aside as more than one builder needs.
3. **GitHub Actions builds and pushes.** This is the least new code, but it isn't a build server, and it keeps the dependence on CI that phase 1 removed.

The operator chose 1, asking for "more simple, like we had before in the Rails era".

## Decisions

Decisions marked *(builder's call, from the design check)* were settled by the designer without the operator. Check them while reading.

1. **The build server is a server with a role.** Servers get a role: `node` (runs apps), `build` (builds images), or none (agent only, as today). It is set on the server's page. The build server runs the Meridian agent like any other server, which is how its row exists. Its page then takes an SSH address, user and port. A nodes project builds on its one `build` server. With none, builds don't run, and the app page says why. *(builder's call, from the design check)*
2. **Meridian reaches the build server's Docker over SSH.** It uses Kaji's SSH dialer and Docker client. They move out of `kaji/internal/` into exported packages, because the server module can't import another module's `internal` packages. The Docker client gains build, push and login calls. Meridian generates the SSH key pair, keeps the private key in its vault (so it needs `MERIDIAN_SECRETS_KEY`), and shows the public key to install on the build server. Host keys are pinned in the database on first use, and a changed key stops builds until the operator accepts it on the server page.
3. **Builds are opted into per app, and deploys per destination.** These are the operator's choice. They are two switches.
   - **Build on push** (per app) builds an image from every commit to the source repo's default branch. It is off for existing apps, so apps whose own CI builds keep doing so, and on for apps made by New app with a source repo in a nodes project.
   - **Deploy on push** (per destination) commits a finished build's tag to that destination's version file. With it off, the build waits under Builds and is deployed with the Deploy button, which now offers built tags.
   - **Roll back turns Deploy on push off for that destination**, so the next push can't silently undo it, and the app page says so.
4. **Meridian finds new commits by polling.** Sync reads only the infra repo today, so this is new work. On each sync, for every app with Build on push, Meridian reads the head of the source repo's default branch. A new head queues a build. A build for the newest commit replaces a queued older one, and the newest commit wins: a later build's deploy supersedes an earlier one's, with no waiting. Builds on one build server run one at a time. *(builder's call, from the design check)*
5. **The build context is the repo's tarball.** Meridian downloads the commit's tarball from GitHub with the project's installation token and posts it to the build server's Docker `/build` endpoint. The build server never sees a GitHub token, and needs no Git. The source repo must be readable through the project's GitHub App installation. When it isn't, the app page says so and no build runs. *(builder's call, from the design check)*
6. **Builds are plain.** The root `Dockerfile`, the whole repository as context, no build arguments or build secrets, and the build server's own CPU architecture. The config schema does not change. *(builder's call, from the design check)*
7. **The image goes to the registry in the app's config.** The tag is the commit's short SHA, as `kamal build` uses. Meridian logs the build server's Docker in with the config's registry credentials, taken from the vault, then pushes. The nodes pull from the same registry, as in phase 1.
8. **A finished build commits its tag only where Deploy on push is on.** That's the same commit Deploy makes today, with `[skip ci]`. From there, phase 1's flow takes over: the release becomes the desired state and the nodes deploy it. A failed build commits nothing. The app page shows the failure and the build log.
9. **Builds have a section of their own.** Each app gets a Builds section listing commit, status (queued, building, pushed, failed, cancelled), duration and the log. A running build can be cancelled. The log keeps the last 1 MiB.
10. **Every node runs every app.** In a nodes project, a role may list `hosts: ["*"]`, meaning every server with the `node` role. A new node gets every app on its next poll, and a node whose role is taken away gets its units removed. Named hosts still work as in phase 1. `"*"` is refused in `ci` projects, which have no node role to expand it to.
11. **Accessories stay where their config names them.** `"*"` is refused for accessories, because a database on every node would be several databases.
12. **`cloudflared` runs on every node.** It is the one exception to decision 11, allowed only for an accessory whose image is `cloudflare/cloudflared`. On nodes projects, `kaji node` starts and keeps the connectors itself, so `kaji accessory up` by hand is no longer needed. *(builder's call, from the design check)*
    - **Starts last, stops first.** A node starts its connector only after every app unit on it has succeeded. It removes the connector before any app, including when the node loses the `node` role. So Cloudflare never routes to a node that would answer 404. This changes the phase 1 contract: a connector accessory can be removed, which no other accessory can.
    - **The Tunnels page.** For nodes projects it writes one `cloudflared` entry with `hosts: ["*"]` in place of one per server. Its coverage check becomes "every node runs every app", which is true by construction. CI projects keep today's per-server connectors. Existing `edge.yml` files aren't rewritten. The page offers the new config to commit.

## What's left to the builder

- The exact build and push calls against the Docker Engine API (`/build`, `/images/{name}/push`), and how their JSON progress streams turn into the build log.
- The schema for builds and server roles. A new migration, `0003`.
- How the Builds section looks, following the app page's existing sections.
- How sync hands a new commit to the build runner. In-process, one goroutine per build server, so a restart re-queues builds left `building`.

## Known limits

- One build server. If it's down, builds wait, and running apps are unaffected.
- Builds use the build server's CPU architecture. A node of another architecture can't run the image, and the agent doesn't report architecture yet.
- No build arguments or build secrets, so a Dockerfile that needs a private package token can't build yet.
- Polling adds one GitHub API call per Build-on-push app per sync, and up to one sync interval of delay before a build starts.
- No build cache is kept between builds beyond what the build server's Docker keeps.
- Every node pulls every image, so disk use grows with the number of apps.
