# Meridian rules

- Never release unless the user explicitly asks for a release in their own words. Releasing means pushing a `v*` tag (which starts `.github/workflows/release.yml`), making a GitHub release, or upgrading the production servers with `install.sh --version`. Committing and pushing to `main` is not a release; it only runs CI.
- Never commit unless the user explicitly asks for a commit in their own words. When a change is finished, leave it uncommitted and say so.

# End-to-end testing

- Test Meridian end to end with [bigint/meridian-test](https://github.com/bigint/meridian-test), a public Turborepo monorepo (local checkout `~/code/meridian-test`). Deploy it as one project with four services: `api` (`apps/api`, a Node API using Postgres and Redis), `web` (`apps/web`, a React page whose server sends `/api/*` to `api.meridian.internal`), `postgres` and `redis`. `web` is served at `meridian-test.yoginth.com` and `api` at `meridian-test-api.yoginth.com`. Both repo services build from the repo root with their own Dockerfile path (`apps/api/Dockerfile`, `apps/web/Dockerfile`) and watch paths. The repo's README lists each service's image, volume, variables, port and health path. A passing run means: `GET /health` on the API returns 200, which needs both databases reachable over `<service>.meridian.internal`; the web page loads and shows both green; and counting a visit and adding a note work, which exercises reads and writes through web → api → Postgres and Redis.
