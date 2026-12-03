# Decisions

Each entry records one choice made where the spec was ambiguous. Meridian takes the simplest option that keeps the database as the record ([decision 73](#73-the-database-is-the-record); before it, Git was). Entries are newest last and keep their numbers for good, so code and commits can cite them. A later entry that reverses an earlier one says so, and the earlier one stays.

To add one, follow the [contributing rules](development.md#contributing): one short entry at the end, with the next number.

## 1. Configs are parsed in a clean subprocess

> **Note:** Superseded by [61](#61-configs-are-parsed-in-process).

`bin/kamal-parse` runs with an empty environment, a timeout, and a temporary checkout as its working directory. ERB in a Kamal config is arbitrary Ruby from the infra repository, so it must not see Meridian's credentials or memory.

## 2. Versions are passed as the placeholder 0 while parsing

> **Note:** Superseded by [61](#61-configs-are-parsed-in-process).

This stops Kamal from shelling out to git. Real versions come from releases.

## 3. Kamal errors are given line numbers

> **Note:** Superseded by [61](#61-configs-are-parsed-in-process).

Kamal's `ConfigurationError` reports a key path such as `servers/web/hosts`. Meridian walks the YAML node tree to find that key's line, so every error renders as `file:line`.

## 4. The infra repository is read through the API, never cloned

Meridian uses the tree API plus blob fetches by SHA, and caches blobs by SHA, so only changed files are downloaded.

## 5. The release reference is a version file

Kamal has no version key in its YAML. Meridian therefore writes a one-line file next to the config, `<config>.version` or `<config>.<destination>.version`, for example `config/deploy.production.version` beside `config/deploy.yml`, and the CI workflow passes `--version "$(cat …)"`. Releases are the commits that touched that file. Without one, each commit to the config is a release, with its short SHA as the version. The spec's other modes (image tag, build argument) are deferred, and nothing is built for them yet.

## 6. An app is one config plus one destination

`config/deploy.yml` with `deploy.staging.yml` and `deploy.production.yml` produces two apps. A config with no destination files produces one.

## 7. A server is identified by its machine ID

The agent sends `/etc/machine-id` (or `MERIDIAN_MACHINE_ID`). Before any agent reports, Git hostnames create placeholder servers, which the first agent that reports a matching hostname claims.

## 8. A preview overlay sits next to its base config

> **Note:** Superseded by [43](#43-previews-are-out-of-the-first-release).

It is `<config base>.pr-<n>.yml`, because Kamal resolves destination files as siblings of `-c`.

## 9. kamal-proxy routes are read from the state file in its volume

> **Note:** Reversed by [35](#35-agents-no-longer-report-kamal-proxy-routes).

Reporting them is opt-in. Meridian never uses `docker exec`.

## 10. Board broadcasts are throttled with Solid Cache

A `write(unless_exist: true, expires_in: 1.second)` key per board group decides whether a refresh goes out now. A change that finds the key taken takes a second, "trailing" key and schedules `BoardRefreshJob` a second later, which refreshes and opens the next window. So the last change always reaches open pages, and a steady stream still refreshes about once a second. A server whose region label changed is refreshed in its old group too.

## 11. Per-server deploy progress is read from agents, not stored

Kamal deploys every host in one CI job, so CI can't report per-server progress. A deploy is done on a server when its agent reports the target version running there. `Deploy` therefore has no `per_server` column.

## 12. Deploys and rollbacks are always direct commits

They change one line, so they go straight to the default branch. The project's pull-request setting applies only to structural changes: new apps, the CI workflow and tunnel connectors.

## 13. A rollback reverts the newest release only

The version file is restored to its content at that release commit's parent. Meridian checks with Git that the release is still the newest commit to the version file, so a change it hasn't synced yet is never reverted past. If the file didn't exist at the parent, there is nothing to roll back to. Rolling back an older release is the same as deploying its version, which the Deploy form already does.

## 14. CI is linked to apps by commit SHA

A run of the deploy workflow is matched to apps through the releases (or Meridian-made deploys) at its `head_sha`. Runs of other workflows are ignored. The workflow therefore needs no knowledge of Meridian.

## 15. App kind and source repository are Docker labels in the config

`labels: { meridian.kind: node, meridian.source: acme/shop }` keeps them in Git, where sync reads them back. As a side effect they are visible on the containers. A YAML comment couldn't be parsed back, and a database column would hold data that isn't in Git.

## 16. Generated configs are validated by Kamal before they are proposed

A pull request Kamal would reject is never opened.

## 17. Secret names come from configs, not from .kamal/secrets files

Those files can contain literal values in some repositories, so Meridian never reads them.

## 18. Redeploy is a workflow_dispatch

Rotating a secret doesn't change any file, so there is nothing to commit. Meridian asks the CI workflow to run again for the version the version file holds at that moment, and CI still runs Kamal. An app without a version file has no version to give Kamal, so it can't be redeployed. The dispatch is recorded as an Event.

## 19. Preview overlays are direct commits, not pull requests

> **Note:** Superseded by [43](#43-previews-are-out-of-the-first-release).

They live only as long as their pull request, and a pull request per preview would bury the real changes.

## 20. Preview runs are matched by run name

> **Note:** Superseded by [43](#43-previews-are-out-of-the-first-release).

The workflow names dispatched runs `deploy <config> <destination>`, because GitHub doesn't report a run's inputs.

## 21. A preview inherits the destination file of its app

> **Note:** Its own `service` was reversed by [42](#42-a-preview-keeps-its-apps-service). Superseded by [43](#43-previews-are-out-of-the-first-release).

It inherits everything except `service` and the proxy host, so settings such as `app_port` carry over. Each role keeps its settings from the base config and the destination file, and only its hosts change (a role's own proxy host becomes the preview hostname). The base config is shared through Kamal's own merge.

## 22. Tailwind replaces hand-written CSS

> **Note:** Reversed by [28](#28-back-to-vanilla-plain-css-partials-and-helpers-no-build-step).

This supersedes the spec's "no Tailwind" and "no build step". `tailwindcss-rails` ships Tailwind 4 as a standalone binary, so there is still no Node. It builds before `test:prepare` and `assets:precompile`, so CI and the Docker image need no extra step. The theme is semantic tokens redefined for dark mode, so views never use `dark:` variants.

## 23. Views are built from ViewComponent components, browsed in Lookbook

> **Note:** Reversed by [28](#28-back-to-vanilla-plain-css-partials-and-helpers-no-build-step).

A component is a Ruby class with a template, so it can be unit-tested and previewed in every state. Lookbook is mounted at `/lookbook` in development only. It turns off CSP for its own pages, and the app keeps its strict CSP.

## 24. A left sidebar replaces the central menu

The main places stay visible, and the search box finds any app, server or project. On phones the same sidebar is a native `popover` drawer, so it needs no JavaScript.

## 25. The Inspector layout, picked from three mockups

> **Note:** The board's side panel was reversed by [46](#46-the-board-and-the-map-have-no-side-panel).

Console (dark and dense), Paper (light and calm) and Inspector were drawn side by side before any code changed. Inspector won: a grid where every cell shows the version actually running, and a side panel for the app you click. The panel is a Turbo Frame, so selecting an app swaps only the panel, and the URL (`?inspect=`) keeps the choice across refreshes. Navigation became an icon rail with a top bar for search, which gives the grid the width it needs. The board now groups servers by region whenever they span more than one region, not only above 30 servers.

## 26. Map dots are SVG links that Turbo visits through a small Stimulus controller

> **Note:** The place panel was reversed by [46](#46-the-board-and-the-map-have-no-side-panel). Dots are still SVG links visited this way.

Turbo reads `link.href` as a string, but inside an `<svg>` it is an `SVGAnimatedString`, so Turbo threw on every click and the browser fell back to a full reload. `svg_link_controller.js` handles the click and calls `Turbo.visit`. Picking a place is a whole-page visit, not a frame, because the ring, the names and the table highlight move with the panel.

## 27. The sidebar collapses with a toggle, picked from three mockups

Toggle (« and »), Peek (a rail that slides out on hover) and Sections (folding groups and recent apps) were drawn first. The toggle won for being predictable. The state is a `sidebar` cookie rather than local storage, so the server renders the right width and the page never jumps. It is a display preference, not a setting, so it stays per browser.

## 28. Back to vanilla: plain CSS, partials and helpers, no build step

> **Note:** Its CSS half is reversed by [60](#60-tailwind-replaces-the-hand-written-css).

This reverses [22](#22-tailwind-replaces-hand-written-css) and [23](#23-views-are-built-from-viewcomponent-components-browsed-in-lookbook) and restores the spec's "no Tailwind, no build step, no component libraries". Tailwind and ViewComponent worked, but they bent the code around them: about 200 arbitrary-value and group variants, `!important` overrides, a form builder that injected class strings, components that couldn't see the controller's form builder, and link-building lambdas passed into components. Meridian now follows how 37signals builds Rails apps: one small CSS file per concern with cascade layers, nesting and custom properties, `light-dark()` for themes, ERB partials and helpers, and inputs styled by element. Lookbook went with ViewComponent. Helpers and partials are covered by helper and integration tests instead. See [Design](design.md).

## 29. The theme is a per-browser cookie, not a user setting

System, Light or Dark, from the account menu. Like the sidebar, it is a display preference of the device in front of you, and a cookie lets the server render the right theme on the first byte. With `light-dark()` the switch is one attribute on `<html>`, and no colour is defined twice.

## 30. Live stats ride a WebSocket the agent opens to ActionCable

A page needs numbers within a second of opening, and a 15-second snapshot can't do that, so Meridian needs a way to reach the agent without connecting in. Long-polling would hold a Puma thread per agent (500 at our target), while ActionCable already holds idle sockets cheaply and is in the stack. The agent stays standard-library Go: it upgrades with `net/http` and frames WebSocket messages itself. Snapshots stay HTTP POSTs. The socket carries only watch leases down and stats frames up.

## 31. Stats stream only while someone watches, under a lease

Streaming Docker stats from every container on 500 servers to Meridian all the time would cost dockerd and SQLite for numbers nobody reads. A page subscribes, Meridian sends the agent "stream for 30 seconds" (relative, so host clocks don't matter) and renews it every 10 seconds while the page is open, throttled to one lease message per server per 5 seconds however many people watch. The page itself performs a renew every 10 seconds, and the server renews the agent's lease only for a page heard from in the last 75 seconds (a hidden tab's timers can slow to once a minute), because ActionCable never times out a silent socket. So a closed, asleep or cut-off page stops the agent on its own. Frames are relayed, never stored. History is a separate, later decision.

## 32. Live logs ride the same line, opt-in, Kamal-only, for deployers

> **Note:** The deployer-only rule was reversed by [45](#45-meridian-is-single-user), and recording each viewing by [47](#47-activity-records-changes-not-page-views).

Logs can hold secrets, which the agent otherwise never sends, so three locks apply. The agent tails nothing without `MERIDIAN_LOGS=1`. It checks every container it is asked for against Kamal's labels itself, not trusting Meridian. Only users who can deploy may open logs, and each viewing is an `Event`.

The page that records the viewing hands its channel a signed grant (`LiveLogs.grant`), bound to the reader, for exactly what it shows. The channels stream nothing else, so every stream is a recorded viewing, and a reconnect is not another one. Tailing uses a lease like the stats one, per container, so nothing streams unwatched. Lines are relayed, never stored. Solid Cable's message retention drops from a day to a minute so they don't linger in its table. An app's logs merge every server it runs on into one timeline, ordered by Docker's timestamps.

## 33. One Cloudflare Tunnel per project, from Git, and Meridian never calls the Cloudflare API

A tunnel serves every app. An accessories-only config (`deploy/edge.yml`, labelled `meridian.kind: accessories`, which the board leaves out and Meridian never deploys) runs one `cloudflared` connector per server, all reading one token secret, and the tunnel routes each hostname to `http://kamal-proxy:80`. Cloudflare sends a request to whichever connector is nearest, so the rule that makes this safe is that every connector's server runs every app the tunnel serves. That is how production runs (every server runs every site), and it is what the Tunnels page checks from Git.

A tunnel per app was tried first and dropped. It multiplied tunnels, tokens and connectors to work around apps spread unevenly, where the honest fix is to run them on the connector servers. The tunnel, its routes and its token are made in Cloudflare by a person. Calling the API would need a credential that can change DNS, which breaks "Git is the record" and "Secrets are write-only".

Preview hostnames can be flat, `pr-<n>-<app>.<domain>`, as an opt-in account setting, because Cloudflare's free certificate covers one level below the domain. Nested stays the default so existing DNS keeps working. The Cloudflare Tunnel guide described it; it went with tunnels.

## 34. App traffic is the kamal-proxy logs, filtered by Meridian

kamal-proxy already logs every request as JSON, with the service it routed to and the container that answered, so traffic needs no new collector. The Traffic page tails `kamal-proxy` on each of the app's servers with the live-logs lease and its locks. Meridian, not the agent, drops other apps' lines, as each batch arrives and only while someone reads that app's traffic. The agent follows a container once however many people read it, so filtering there would mean one stream per filter, and the agent stays a dumb, read-only pipe. Lines are relayed, never stored. See [Traffic](../docs/guides/traffic.mdx).

## 35. Agents no longer report kamal-proxy routes

This reverses [9](#9-kamal-proxy-routes-are-read-from-the-state-file-in-its-volume). The agent read the state file and sent `proxy_routes`, but nothing in Meridian ever used them. Git says which hosts an app should answer, and Traffic reads kamal-proxy's logs ([34](#34-app-traffic-is-the-kamal-proxy-logs-filtered-by-meridian)). The feature asked for a root agent and an extra volume for nothing, so it is gone. The research was kept in the architecture notes of the time, in case routes were ever worth showing.

## 36. A server is stale after three agent intervals

The agent sends `interval_seconds` in every snapshot. Meridian stores it on the server and calls the server stale after three times that, never under 45 seconds, and assumes 15 when a snapshot carries none. A fixed 45 seconds showed an agent with a longer `MERIDIAN_INTERVAL` as stale between every snapshot.

## 37. A silent server can be reclaimed

A server Git places whose agent has been silent for 10 minutes can be claimed by an agent with a new machine ID and a matching hostname: the machine was rebuilt. Shorter silences, and servers Git doesn't place, are never taken over, so two live machines can't swap identities.

## 38. The agent and its socket proxy have a network of their own

`tecnativa/docker-socket-proxy` with `CONTAINERS=1` allows every GET under `/containers` (inspect with its environment, archive, export, logs), and no finer filter exists. So the proxy can't sit on Kamal's `kamal` network, where apps and previews run. Kamal 2.12 supports `network:` on accessories but creates only `kamal`, so the `meridian` network is a one-time `docker network create` per host.

## 39. Previews skip pull requests from forks

> **Note:** Superseded by [43](#43-previews-are-out-of-the-first-release).

A fork's code is anyone's code, and a preview runs it on real servers with the app's secrets. The activity log says when one is skipped.

## 40. A config gets one preview per pull request, even with several destinations

> **Note:** Superseded by [43](#43-previews-are-out-of-the-first-release).

They would all share `<config>.pr-<n>.yml`. The preview inherits the destination it already runs, or else the first one alphabetically.

## 41. CI removes a preview with kamal app remove, not kamal remove

> **Note:** Superseded by [43](#43-previews-are-out-of-the-first-release).

A preview shares the base config's accessories, registry login and kamal-proxy, which `kamal remove` takes down too. `kamal app remove` takes only the preview's containers, images and proxy route.

## 42. A preview keeps its app's service

> **Note:** Superseded by [43](#43-previews-are-out-of-the-first-release).

A preview runs the app's image, and `kamal deploy --skip-push` checks that the image's `service` label matches the config's service before it boots anything. A preview renamed to `<service>-pr-<n>` therefore never deployed. Kamal already tells destinations apart in container names, labels, proxy routes and `kamal app remove`, so the `pr-<n>` destination is enough. Tried in the lab on Kamal 2.12.0: the preview and the app run side by side on one server, and removing the preview leaves the app's containers, image and route alone.

## 43. Previews are out of the first release

Pull request previews were removed to keep the first release small. Meridian has no Previews page or settings, handles no `pull_request` webhook, and its CI workflow only runs `kamal deploy`. A `<config>.pr-<n>.yml` is a destination like any other. This supersedes [8](#8-a-preview-overlay-sits-next-to-its-base-config), [19](#19-preview-overlays-are-direct-commits-not-pull-requests) to [21](#21-a-preview-inherits-the-destination-file-of-its-app), and [39](#39-previews-skip-pull-requests-from-forks) to [42](#42-a-preview-keeps-its-apps-service).

## 44. Meridian polls GitHub instead of taking webhooks

> **Note:** Superseded by [73](#73-the-database-is-the-record): pushes arrive by webhook, with a 60-second poll as the fallback.

Meridian learns of pushes and workflow runs only by polling: every 30 seconds it reads each project's branch head and its deploy workflow's recent runs. ETags make an unchanged repository cost no rate limit. Webhooks only made updates arrive up to 30 seconds sooner, and in exchange Meridian needed an address GitHub could reach, a webhook secret, a signed endpoint and a second code path into the same sync. Meridian on a private network or behind a tunnel now needs nothing from GitHub's side.

## 45. Meridian is single-user

*Superseded by [decision 72](#72-a-team-signs-in-as-themselves).* The one account made at first run can do everything, and every button shows. The viewer, deployer and admin roles, **Settings → People** and the `user.created` and `user.removed` events are gone. Meridian runs one person's fleet, so roles only hid buttons from the person who set it up. Git still names whoever acted, in each commit's `Meridian-Actor:` trailer.

## 46. The board and the map have no side panel

An app's name on the board opens the app's page, and a place on the map opens its server, or the board filtered to its region when it has several. The inspector and the place panel repeated what those pages show, and gave the grid and the map less width. The app's page is the one place to deploy, redeploy and roll back. This reverses the board's panel in [25](#25-the-inspector-layout-picked-from-three-mockups) and the place panel in [26](#26-map-dots-are-svg-links-that-turbo-visits-through-a-small-stimulus-controller).

## 47. Activity records changes, not page views

Opening logs or traffic no longer adds `logs.viewed` or `traffic.viewed`. A page view is a read, and those rows buried the deploys and settings changes Activity is for. Streams still need a signed grant from the page that shows them, so a channel streams nothing a page didn't hand out. This reverses the recorded viewing in [32](#32-live-logs-ride-the-same-line-opt-in-kamal-only-for-deployers).

## 48. Configs are parsed as their own user

> **Note:** Superseded by [61](#61-configs-are-parsed-in-process).

`bin/kamal-parse` runs as `meridian-parse`, through `sudo`, which the image allows `rails` for `/usr/bin/env` only. An empty environment, as in [1](#1-configs-are-parsed-in-a-clean-subprocess), wasn't enough: as Meridian's own user, ERB could read `/proc/1/environ`, holding `SECRET_KEY_BASE` and the GitHub App's key, and read or write the SQLite databases. The entrypoint makes `storage`, `tmp` and `log` readable by `rails` only, and the parse writes its files into a folder of its own, from its standard input. A separate container would isolate more, the network too, but would make Meridian two containers to install.

## 49. One migration builds the schema

Before anyone ran Meridian, the migrations that added and then dropped previews, identities, roles and page-view events were folded into one, `CreateMeridian`, which builds today's schema directly. It keeps the first migration's version, so a database the old ones made counts it as run. Every later schema change is a migration of its own.

## 50. Nothing is kept for a user who can't be removed

With one user ([45](#45-meridian-is-single-user)), nobody is ever removed, so deploys and events no longer copy the actor's name aside, and a secret no longer records who set it: it was always you. A deploy or event with no actor came from Git or from Meridian itself. A cable checks who is reading when it subscribes; signing out hangs it up.

## 51. A server is placed with lat and lng

The agent's `lat` and `lng` labels place a server on the map. `latitude`, `lon` and `longitude` worked too, but the servers page hid only `lat` and `lng` among the labels, so the other spellings showed up twice. One spelling is less to explain.

## 52. A failed read of GitHub belongs to the project, not the job

`ProjectSyncJob` keeps GitHub's error on the project and succeeds, since the next try is 30 seconds away. The project's page shows the error at once. **Needs attention** waits until Meridian hasn't read the repository for two minutes (four rounds), so one failed request or a long first sync isn't news. The same two minutes catch a sync job that crashes or never runs, which leaves no error to keep. The board's redraw rides on `ReconcileProjectsJob` while a project is unsynced, as `SilentAgentsJob` does for quiet agents.

## 53. A rate limit stops every request on its installation until GitHub's time

GitHub counts requests per App installation, or per token's owner, and may block an integration that keeps asking after it was refused. So once it says too many requests, no request goes out with that installation or token, deploys included, until `retry-after`, or the hourly reset when the hour's limit is used up, or one minute when GitHub gives neither. The time is kept in the cache, which every Puma worker shares. There is no reserve held back for deploys: with ETags an unchanged repository costs nothing, so the limit runs out only in a burst, and then a deploy would be refused too.

## 54. Version files are read in GraphQL batches, and a poll never queues

A release's version is what its version file held at that commit. Through the contents API that was one request per commit: about 21 per app, so the first sync of 200 apps made 4,200 requests, most of a GitHub App installation's hourly 5,000, one after another. The commit list still comes from REST, which gives author, date and message. The files' texts come from GraphQL, `repository.object(expression: "<sha>:<path>")`, 100 to a request, for every app the sync covers. GraphQL counts against a limit of its own, at one point a request. A file that wasn't there at that commit answers `null`, and its release is named by its short SHA, as before.

A long first sync also outlasted Solid Queue's default three-minute hold on the repository. A sync for the same repository could then start beside it, read the same history and spend the same requests again, while `ReconcileProjectsJob` queued another every 30 seconds. `ProjectSyncJob` now holds its repository for up to 30 minutes, and a worker that dies gives it back when Solid Queue prunes it. The 30-second poll is `ProjectPollJob`, which shares the repository's hold and is dropped (`on_conflict: :discard`) when a sync is running or waiting. A sync someone asked for, such as **Sync now**, still waits its turn, so new settings are never skipped.

## 55. Go and Next.js replace Rails

Meridian is a Go server and a Next.js app on Node, in one container, with SQLite. The maintainer chose the stack for its value to them as a career, and rewrote the whole app rather than part of it, so there is one way to do each thing. This reverses principle 7, "the Rails way", and [decision 28](#28-back-to-vanilla-plain-css-partials-and-helpers-no-build-step)'s "no build step": the web app is built once, in the image. The Go server owns the data, every rule and the only database connection, behind an OpenAPI contract (`server/api/openapi.yaml`). Next.js renders pages from that API, holds no state and no secrets, and runs as its own user. Kamal configs are still parsed by Kamal itself, so Ruby stays in the image for `parser/` only.

Upgrading keeps the data: the Go server migrates the Rails database in place, at the same path, owned by the same uid. Sessions start over, so everyone signs in once.

## 56. In-memory state replaces the Solid adapters

Solid Queue, Solid Cache and Solid Cable each kept a SQLite file of their own. The Go server is one process, so it keeps what they held in memory: the sync scheduler's state, rate limits, the hold GitHub's rate limit puts on an installation, run marks, live leases and page refreshes. None of it needs to survive a restart. A restart re-reads Git within 30 seconds, and the agents' next snapshots and open pages renew the rest. This replaces [decision 10](#10-board-broadcasts-are-throttled-with-solid-cache): page refreshes are throttled in the hub. The three old database files can be deleted after upgrading.

## 57. Meridian's own hub replaces ActionCable

Agents in the field speak Action Cable's JSON protocol on `/cable`, and must keep working unchanged, so the Go server speaks that protocol to them: the welcome, the pings, the `AgentChannel` subscription, leases and frames, byte for byte. Browsers read on `/live`, a plain WebSocket per stream with messages of Meridian's own. A browser may read logs or traffic only with a grant the page's API call signed for that user and exactly those containers, as before. This replaces the mechanism of [decision 30](#30-live-stats-ride-a-websocket-the-agent-opens-to-actioncable), not what it decided.

## 58. Browser tests are allowed

The Rails app had no browser tests; the CSP and the pages were tested through integration tests. A Next.js app renders and runs in the browser, so a few things only a browser shows: that the Content Security Policy allows every page, that forms work without JavaScript, that the sidebar and theme render with no flicker. Playwright tests these against the real Go server and Next.js (`web/e2e`). They stay few: a change is tested in Go or with the web app's unit tests first.

## 59. Kaji and Torii replace Kamal

Kaji, a deployer, and Torii, a proxy, both in Go, replace Kamal and kamal-proxy. Meridian owns its one deploy path, under names of its own, and Ruby leaves the image once the product is rewired to them. That rewiring is not done: the server, the templates and the CI workflow still deploy with Kamal, and Kaji and Torii stand beside it, built and run end to end in the local lab. This supersedes the last sentences of [decision 55](#55-go-and-nextjs-replace-rails) that left Kamal parsing configs: the server will load them with `kaji/appconfig`, and `parser/` and Ruby go.

Kaji runs in CI over SSH, as Kamal did, so Meridian still never touches a server and the agent stays read-only. Its config is a format of Meridian's own, with no ERB, and `kaji import` converts a Kamal config once. Torii runs on every server as one container, driven through `docker exec torii torii …`, with no network-facing admin port: its control socket is a file in the container. Kaji keeps the container names and labels the agent already reads, and Torii writes request lines in the shape the traffic view reads, so agents in the field work unchanged.

## 60. Tailwind replaces the hand-written CSS

The web app is styled with Tailwind 4 again, and the hand-written stylesheets are gone. This reverses the CSS half of [decision 28](#28-back-to-vanilla-plain-css-partials-and-helpers-no-build-step) and brings back [decision 22](#22-tailwind-replaces-hand-written-css), for the reason of [decision 55](#55-go-and-nextjs-replace-rails): the maintainer chose the stack for its value as a career, and Tailwind is what Next.js jobs ask for. The build step 28 removed already came back with Next.js.

Decision 22 failed because the code bent around Tailwind: arbitrary values, `!important`, class strings injected from builders. Three guards keep that from happening here. A test (`web/test/tailwind-classes.test.ts`) fails on bracketed values, arbitrary variants and properties, `!important`, raw palette colours, `dark:` variants and any `px` in the CSS. Tailwind's default tokens are used as they are, with no pixels, so sizes snap to its scale and text is a little larger than before. And the look lives in small components (`web/components/ui/`) with no `@apply`, so a class string is written once. What utilities can't say stays in `web/app/styles/app.css`, in blocks marked as exceptions. See [Design](design.md).

## 61. Configs are parsed in process

The server reads configs with `kaji/appconfig`, in its own process, the same package `kaji deploy` loads them with. Kaji's format has no ERB and no interpolation, so a config can't run code, and there is nothing to keep apart from Meridian's keys and data. So there is no subprocess, no parser user and no placeholder version, and errors carry their file and line from the YAML itself. `parser/`, Ruby, `meridian parse-check` and the `meridian-parse` user are gone, and the image is Go and Node only. This supersedes [1](#1-configs-are-parsed-in-a-clean-subprocess), [2](#2-versions-are-passed-as-the-placeholder-0-while-parsing), [3](#3-kamal-errors-are-given-line-numbers) and [48](#48-configs-are-parsed-as-their-own-user), and finishes the rewiring [decision 59](#59-kaji-and-torii-replace-kamal) left open: the templates and the CI workflow deploy with Kaji, and Torii is the proxy on every server.

It is a clean break. A Kamal config in an infra repository is that config's parse error, such as `unknown key "service"`, and its app is kept as the last good parse left it until the config is converted. `kaji import` converts one config at a time. Meridian keeps no second reader for the old format.

## 62. Deploy mode is a project setting

> **Note:** Superseded by [73](#73-the-database-is-the-record).

A project deploys either with CI (`ci`, the default) or with Meridian's servers (`nodes`), set per project, because a repository is one project and one team's choice. Existing projects stay `ci` and behave exactly as before. Switching to `nodes` needs `MERIDIAN_SECRETS_KEY`, and switching back is always allowed. Git is the record in both: configs and version files stay in the infra repository, and Deploy and Roll back still commit. Meridian's own version commits on a `nodes` project carry `[skip ci]`, and the guide tells users to delete `.github/workflows/meridian-deploy.yml` when they switch, since a push of their own would otherwise start it. Placement stays `hosts:` in the config. The design was the phase 1 spec, since removed with the Git-driven model it described.

## 63. A kaji node reconciles, and Meridian never connects in

`kaji node`, a long-running Kaji command in a container on each server with the Docker socket, asks Meridian for the units Git places on its server and makes it so, reusing Kaji's per-host deploy against the local socket. This extends [decision 59](#59-kaji-and-torii-replace-kamal): Kaji no longer runs only in CI over SSH. Nodes pull, about every 5 seconds, so Meridian needs no SSH key and still never connects in, and a node that can't reach Meridian keeps what runs. Only a per-server token that an agent's snapshot has bound to a server may read desired state, so a node sees only its own server's units. The agent stays read-only and unchanged. The types are in `kaji/nodeapi`, shared by both sides. Meridian connects to no server, except to build, in [decision 68](#68-builds-run-over-ssh-on-one-build-server).

## 64. Meridian keeps encrypted secret values for nodes

> **Note:** Superseded by [73](#73-the-database-is-the-record): every service's variables are sealed in Meridian, per service.

A node can't read GitHub's secrets, so for a `nodes` project Meridian holds the values, sealed with AES-256-GCM under `MERIDIAN_SECRETS_KEY`, bound to `<project id>/<name>` so a value can't be moved to another name. They are never logged, never returned by the API, and never in an event or a report's error. A node gets only the secrets its server's units need. A unit missing a value is left out, not run with an empty one. This changes the first half of README principle 4, "values go straight to GitHub": for `ci` projects that still holds, and for `nodes` projects the values live encrypted in Meridian. If the key is lost, each secret is set again.

## 65. A node removes only what Meridian lists

Removal is explicit. A node removes an app's containers only for keys in `Desired.Remove`, so a failed fetch, an empty answer or a missing unit can never remove anything. Meridian lists a key when this server reported that unit, the unit's project is still `nodes`, and the app is gone from Git. Switching a project back to `ci` or deleting it from Meridian removes nothing. Accessories, databases among them, are never removed by a node, except a tunnel connector, in [decision 71](#71-the-tunnel-connector-starts-last-and-stops-first). An app moved to another server is not removed from the old one yet.

## 66. A nodes deploy's status comes from the nodes' reports

A node reports each unit as applying, succeeded, failed or removed. A deploy is in progress once any assigned server reports applying at its version, a success when every assigned server reports succeeded, and a failure when any reports failed. Only reports sent since the deploy was created count, so an older report never settles a newer deploy of the same version. Workflow runs aren't polled for a `nodes` project. A push that puts a new version in a version file becomes a deploy, with no actor, and Redeploy creates a deploy row too and is refused for an app with no server assigned. There is no timeout: a server that never reports leaves its deploy in progress.

## 67. Servers have roles

> **Note:** Superseded by [74](#74-one-installer-three-roles-joined-with-one-line).

A server has one role, `node` or `build`, or none, set on its page. `node` marks a server that runs apps for every `hosts: ["*"]`, and `build` marks the one server that builds images. A server can't be both, and only one server is the build server. A role is Meridian's own data and not Git's, so it isn't in a config, and a server with no role changes nothing for anything that names it in `hosts:`. The design was the phase 2 spec, since removed with the Git-driven model it described.

## 68. Builds run over SSH on one build server

> **Note:** Superseded by [74](#74-one-installer-three-roles-joined-with-one-line): `kaji build` on the builder polls Meridian, and Meridian never connects in.

Meridian builds an app's image on its build server, over SSH, with an ed25519 key of its own that is sealed under `MERIDIAN_SECRETS_KEY`. This is the one place Meridian connects to a server, which [decision 63](#63-a-kaji-node-reconciles-and-meridian-never-connects-in) said it never does for nodes. The connection reaches only the build server's Docker, and the operator adds the key to its `authorized_keys` by hand. Host keys are pinned on first use, and a changed key leaves builds queued until the operator accepts it. The GitHub installation token never leaves Meridian: the source goes to the build server as a tarball Meridian fetched. A builder in Meridian's own container was rejected because it would need the Docker socket. A node doing the building was rejected because every node would then need the source token and a registry login that can push.

## 69. Build and deploy on push, with roll back pausing it

> **Note:** Superseded by [73](#73-the-database-is-the-record): one auto-deploy switch per service, which a rollback still pauses.

Two switches decide how far a push goes. **Build on push** is per app, and **Deploy on push** is per destination. With Build on push on, Meridian builds the newest commit of the source repo's default branch that lacks `[skip ci]`. With Deploy on push on, it commits the built tag to the version file, as a person's Deploy would. With Deploy on push off, the tag waits in the Deploy panel. Meridian's own version commits carry `[skip ci]`, so a source repo that is the infra repo doesn't build in a loop. Roll back turns Deploy on push off, because the next build would otherwise undo it. Turning it on again is a person's choice.

## 70. `"*"` means every node

> **Note:** Superseded by [73](#73-the-database-is-the-record): Meridian places each service on a node.

In a `nodes` project, `hosts: ["*"]` places an app on every server with the `node` role, so a new node runs every app with nothing to edit. This changes [decision 62](#62-deploy-mode-is-a-project-setting)'s "Placement stays `hosts:` in the config" only by one word: placement is still `hosts:`, and `"*"` is a name for a set Meridian knows. It is refused in a `ci` project, which deploys to the hosts it names. An accessory can't use it, except `cloudflare/cloudflared`, since a database on every node is never what anyone meant. An accessory on a named server that has no role stays there.

## 71. The tunnel connector starts last and stops first

> **Note:** Superseded by [73](#73-the-database-is-the-record): Cloudflare Tunnel is out of milestone 1.

A Cloudflare Tunnel's connector in a `nodes` project is one `cloudflared` accessory with `hosts: ["*"]`. Cloudflare sends a request to the nearest connector, so a connector that starts before the apps would answer `404`. Each node starts it only after all its app units succeeded, and removes it before any app. If removing it fails, the apps stay up, because a connector left running is a smaller harm than apps taken down. A connector already running stays up when a new app unit fails, because taking it down would turn one bad app into a fleet-wide outage. A node removes only what Meridian lists ([decision 65](#65-a-node-removes-only-what-meridian-lists)), with one exception: when a connector unit is applied again without an accessory it ran before, as a renamed connector, the node takes that old connector down. This replaces the tunnel guide's manual `kaji accessory up` step, for `nodes` projects only.

## 72. A team signs in as themselves

> **Note:** Superseded by [78](#78-meridian-is-for-one-person).

Anyone signed in can invite someone by email from **Settings → People**. The invite is a link, shown once, that works for 7 days and only once; Meridian stores only its SHA-256 digest and sends no email. Accepting it makes a user with the invited address and signs them in. Anyone signed in can withdraw an invite or remove another person, which signs them out everywhere; nobody can remove themselves, so a Meridian always has someone who can sign in. There are no roles: everyone can do everything, as in [decision 45](#45-meridian-is-single-user), which this supersedes, because Meridian is now a team's platform rather than one person's fleet. The events are `user.invited`, `user.joined` and `user.removed`.

## 73. The database is the record

Meridian is a self-hosted platform, not a view of an infra repository: projects, services, settings, variables and deployments live in its database and are changed in the UI. This supersedes Git as the record, `ci` and `nodes` modes, version files, Kaji configs for apps, and the CI workflow; there is no upgrade path from v0.x, and installs start fresh. A service's settings are one JSON document with a staged draft beside it, and a deployment snapshots the image, the settings and the sealed variables, so it never changes and a rollback is exact. A rollback also pauses auto-deploy, as [decision 69](#69-build-and-deploy-on-push-with-roll-back-pausing-it) did, so the next push can't undo it. Variables are sealed per service under `MERIDIAN_SECRETS_KEY` and readable by anyone signed in, which relaxes README principle 4 from "write-only" to "encrypted at rest, never in logs, events or builds". Pushes arrive by webhook, with a 60-second poll of each auto-deploy service's head as the fallback, so a Meridian GitHub can't reach still deploys. The design is [the spec](specs/2026-12-03-self-hosted-railway-design.md).

## 74. One installer, three roles, joined with one line

`install.sh` sets up every server with any mix of `control`, `builder` and `node`, as systemd units that each `docker run` one container, and running it again upgrades without new keys or a new identity. A server joins with a single-use token that expires in an hour, from **Servers → Add server**, and gets a per-server agent token. The control plane has no domain at first, so it serves a self-signed certificate and every join line carries the SHA-256 pin of its public key, which the installer, the agent, `kaji node` and `kaji build` all enforce, so tokens and variables never go to anyone else. Builds run only on the builder, whose `kaji build` polls for jobs as `kaji node` polls for units, so Meridian still never connects in. This replaces the SSH build server of [decision 68](#68-builds-run-over-ssh-on-one-build-server) and the roles of [decision 67](#67-servers-have-roles).

## 75. Meridian keeps its servers on a WireGuard mesh

Every server is a WireGuard peer of every other, on UDP 51820. Addresses come from `10.210.0.0/16` in join order, and each node's containers get `10.211.<k>.0/24`, so a node's services are routable from every server and two nodes never clash. Keys are made on the server and only public keys pass through Meridian, in desired state. `kaji node` applies the mesh before any unit, with kernel WireGuard when it can create the link and `wireguard-go` otherwise, because a Proxmox LXC container usually has no kernel module. The builder's registry listens only on its mesh address, over plain HTTP, since the mesh already encrypts; nodes list `10.210.0.0/16` as insecure registries. Docker Swarm and k3s were set aside: they would hand the deploy path to another orchestrator and are heavy in LXC.

## 76. A generated domain is sslip.io on the service's node

In milestone 1 a service's domain is `<service>-<project>-<4 hex>.<node public IP with dashes>.sslip.io`, served by Torii on the node it runs on, with Torii's own Let's Encrypt certificate. It needs no DNS and no setting. The spec's wildcard base domain moves to milestone 2, because a wildcard pointing at several nodes needs every node to route every service and share certificates, which arrive with cross-node proxying and central ACME. The cost is a domain that changes when a service moves to another node.

## 77. Placement reads free memory from the snapshot, when the agent sends it

A snapshot may carry an optional `host` object with `memory_used` and `memory_total`, and Meridian keeps the difference as the server's free memory. Placement picks the live node with the most, and a node that never said counts as none free, so ties and silence go to the lowest id. Agents in the field send no `host` yet and keep working. A service stays on its node while that node is live and still a node; a deleted node's services move at their next deploy. Deleting a server revokes its token, so the old server can't fetch what to remove and its containers keep running until someone cleans the box; Meridian forgets the server rather than draining it. A node with only an IPv6 public address gives its services no generated domain in this milestone.

## 78. Meridian is for one person

The account made at first run is the only one. Invites, **Settings → People** and removing a user are gone, with the `/invite/:token` page, the `/api/people`, `/api/invites` and `/api/users/{id}` endpoints and the `invites` table, which migration 0003 drops. This supersedes [decision 72](#72-a-team-signs-in-as-themselves): an install runs one person's servers, so letting others in only added a way in. Sign-in, sessions, the setup code and changing your own name, email address and password stay. Old `user.invited`, `user.joined` and `user.removed` events stay in Activity as they were.
