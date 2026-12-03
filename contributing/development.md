# Development

This page is for working on Meridian itself. To run Meridian for your fleet, see [Install](../docs/install.mdx). To run the installer, the mesh and a whole deploy on pretend servers on one laptop, see [Lab](../lab/README.md).

## Set up

You need these on your machine:

| Tool | Version | Used for |
| --- | --- | --- |
| Go | `server/go.mod`, `agent/go.mod`, `kaji/go.mod` and `torii/go.mod` (`1.27`) | The server, `meridian-agent`, Kaji and Torii |
| Node | `24`, with corepack for pnpm | The web app, and this docs site |
| Docker | any current | The image and `script/smoke.sh` |

### 1. Install what it needs

```bash
bin/setup
```

`bin/setup` installs the Go modules and the web app's packages. It is safe to run again at any time.

### 2. Start the app

```bash
bin/dev
```

`bin/dev` runs the Go server on port `3000` and the Next.js dev server on `127.0.0.1:3001` behind it. Open `http://localhost:3000`. The database is `storage/dev/production.sqlite3`; delete `storage/dev/` to start over. Ctrl-C stops both.

### 3. Create your account

Open `http://localhost:3000`. Meridian sends you to `/first_run`, which asks for a setup code. The code is in the server's log as `Meridian setup code: …`, or you can print it:

```bash
cd server && SECRET_KEY_BASE=development-secret-key-base-not-for-production go run ./cmd/meridian setup-code
```

### 4. Connect GitHub

The quickest way is **Settings → GitHub**, which makes Meridian's own GitHub App. For reading repositories without one, a personal access token works:

```bash
GITHUB_TOKEN=github_pat_… bin/dev
```

A GitHub App works too, with `GITHUB_APP_ID` and `GITHUB_APP_PRIVATE_KEY`. See [Environment](../docs/reference/environment.mdx) and [GitHub App](../docs/reference/github-app.mdx).

## Run the checks

`bin/ci` runs every check that must pass before a change lands, and says which failed at the end. CI runs the same script, builds the agent image, and runs `script/smoke.sh` against the app image.

| Step | Command |
| --- | --- |
| Agent: vet, staticcheck, test | `cd agent && go vet ./...`, `staticcheck ./...`, `go test -race ./...` |
| Kaji, Torii: format, vet, staticcheck, govulncheck, test | In `kaji/` and in `torii/`: `gofmt -l .`, `go vet ./...`, `staticcheck ./...`, `govulncheck ./...`, `go test -race ./...` |
| Server: format, vet, staticcheck, govulncheck | `gofmt -l .`, `go vet ./...`, `staticcheck ./...`, `govulncheck ./...` |
| Server: generated code is current | `cd server && go generate ./... && git diff --exit-code -- .` |
| Server: test | `cd server && go test -race ./...` |
| Web: install, audit | `pnpm install --frozen-lockfile`, `pnpm audit --prod --audit-level high` |
| Web: generated types are current | `pnpm generate && git diff --exit-code -- lib/api` |
| Web: lint, types, test | `pnpm lint`, `pnpm typecheck`, `pnpm test` |
| Web: end to end | `pnpm e2e` |

Staticcheck and govulncheck must be installed once, at the versions CI pins:

```bash
go install honnef.co/go/tools/cmd/staticcheck@2026.2.2
go install golang.org/x/vuln/cmd/govulncheck@v1.10.0
```

## Change the API

The API's contract is `server/api/openapi.yaml`. After changing it, or a query in `server/internal/store/queries/`:

```bash
cd server && go generate ./...   # the Go handlers' types and sqlc's queries
cd web && pnpm generate          # the web app's types
```

`bin/ci` fails while either is out of date.

## Run the tests

```bash
cd server && go test -race ./...                       # the server
cd server && go test -run TestBoard ./internal/fleet/  # some of it
cd web && pnpm test                                     # the web app's unit tests
cd web && pnpm e2e                                      # the browser tests
cd agent && go test -race ./...                         # the agent
cd kaji && go test -race ./...                          # Kaji
cd torii && go test -race ./...                         # Torii
```

- **GitHub is faked** by `server/internal/githost/githubtest`, a fake GitHub API that Meridian's real client runs against. `server/cmd/fake-github` serves one to a whole install, for `script/lab-platform-e2e.sh`.
- **Meridian and `kaji node` share one contract,** `kaji/nodeapi`: the server builds the desired state and reads the reports with the same types the node uses. It is the only package the server imports from `kaji/`.
- **Old databases are refused.** `server/internal/store/testdata/v01.sql` is a database written by a v0.x release, and the store's tests check that `Migrate` refuses it with `ErrOldDatabase` rather than touching it. There is no upgrade path from v0.x.
- **The browser tests** start the real Go server and Next.js on ports 3100 and 3001 (`web/e2e/serve.sh`), and check every page against the Content Security Policy.

## Work on the docs

This site is a [Mintlify](https://mintlify.com) project in `docs/`. `docs/docs.json` holds the navigation, every page is an `.mdx` file, and shared pieces are in `docs/snippets/`. `bin/docs` runs the Mintlify CLI, pinned to `mint` in the script, through `npx`. It needs Node `20.17` or later.

```bash
bin/docs              # preview at http://localhost:3333 (PORT= to change)
bin/docs check        # what CI checks: validate, broken links, accessibility
bin/docs changelog    # write docs/changelog.mdx from CHANGELOG.md (bin/docs does this anyway)
```

- **Add a page.** Create the `.mdx` file with `title`, `description` and `icon` in its frontmatter, then add its path to `docs/docs.json`.
- **Change the changelog.** Edit `CHANGELOG.md`, never `docs/changelog.mdx`. `script/docs-changelog.mjs` turns each `## ` release into an `<Update>` and escapes what MDX would read as code. `bin/docs` writes the page before every preview and check, and git ignores it, so only `CHANGELOG.md` is committed.
- **Link between pages** with site paths such as `/guides/deploy`, not file names.

The CI workflow's `docs` job runs `bin/docs check`. It checks only and publishes nothing.

The site ships as a container. `docs/Dockerfile` runs `mint export`, which writes the site as static files, and serves them with nginx on port `8080`, with `/up` for Torii. Build it from the repository root, because the Changelog page comes from `CHANGELOG.md`: `docker build -f docs/Dockerfile -t meridian-docs .`. The Release workflow publishes `ghcr.io/bigint/meridian-docs` with every version tag. `.github/workflows/docs-deploy.yml` also builds and pushes `ghcr.io/bigint/meridian-docs:<commit>` whenever `main` changes what the site is built from, and hands that tag to the repository that runs `meridian.yoginth.com`. Keep `MINT_VERSION` in the Dockerfile the same as in `bin/docs`.

## Other tools

| Command | What it does |
| --- | --- |
| `meridian agent-token LABEL…` | Makes an agent token per label in `MERIDIAN_DATA_DIR`'s database. |
| `meridian join-token --roles R[,R…]` | Makes a one-time join token in `MERIDIAN_DATA_DIR`'s database. `script/lab-dev-servers.sh` uses it. |
| `node script/world-map.mjs ne_110m_land.geojson` | Regenerates `web/public/world.svg` from Natural Earth's land outlines. |
| `script/smoke.sh` | Builds the image, runs it, and checks it serves, keeps its users apart and stops cleanly. |
| `script/lab-install-e2e.sh`, `script/lab-platform-e2e.sh`, `script/lab-dev-servers.sh` | Run the installer and a whole deploy on pretend servers, or join pretend servers to `bin/dev`. See [Lab](../lab/README.md). |

The full list of commands is on [Commands](../docs/reference/commands.mdx).

## Contributing

Meridian aims to be small, clear and boring in the best way. The rules are in [`CONTRIBUTING.md`](https://github.com/bigint/meridian/blob/main/CONTRIBUTING.md). Use small conventional commits, such as `feat(board): …`, `fix(agent): …` or `docs: …`. Add a line to `CHANGELOG.md` under `## Unreleased` for anything a user would notice. The pull request template asks for the same three things: `bin/ci` passes, a changelog line, and no real infrastructure.

## Release

A release is a Git tag. Pushing a tag that starts with `v` runs `.github/workflows/release.yml`, which builds five images for `linux/amd64` and `linux/arm64` and pushes them to the GitHub Container Registry:

| Image | Built from | Tags |
| --- | --- | --- |
| `ghcr.io/<owner>/meridian` | `Dockerfile` | the tag, and `latest` |
| `ghcr.io/<owner>/meridian-agent` | `agent/Dockerfile` | the tag, and `latest` |
| `ghcr.io/<owner>/meridian-torii` | `torii/Dockerfile` | the tag, and `latest` |
| `ghcr.io/<owner>/meridian-kaji` | `kaji/Dockerfile` | the tag, and `latest` |
| `ghcr.io/<owner>/meridian-docs` | `docs/Dockerfile`, from the repository root | the tag, and `latest` |

The workflow passes the tag as the `VERSION` build argument to every image but the docs. The app's `Dockerfile` bakes it into `MERIDIAN_VERSION`, which the account menu shows. The agent, Torii and Kaji stamp it into their binaries. The docs image takes no version.

Then it builds `kaji` for Linux (amd64, arm64) and macOS (arm64), and attaches the binaries and `checksums.txt` to the GitHub release.

The Torii image's package must be public on GHCR, since `kaji node` pulls it without registry credentials. Making it public is a one-time step in the package's settings.

### 1. Name the release in the changelog

In `CHANGELOG.md`, rename `## Unreleased` to the version and date, for example `## v0.2.0 (2027-01-15)`, and start a new empty `## Unreleased` above it if there is more to come.
### 2. Bump the pinned versions

The docs and the README name the current release by hand. Before tagging, find the previous tag wherever it appears and replace it with the new one:

```bash
git grep -nF "$(git describe --tags --abbrev=0)" -- README.md docs .github
```

That covers `docs/reference/agent-protocol.mdx` and the bug report template; the install pages use `main` and `--version`, so they need no bump. Leave `CHANGELOG.md` alone.
### 3. Commit, tag and push

```bash
git commit -am "chore(release): v0.2.0"
git tag v0.2.0
git push origin main v0.2.0
```

Then upgrade your own install as [Upgrading](../docs/operate/upgrading.mdx) describes.
