# Go and Next.js rewrite, phase 2: the Git side. Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A person signs in, adds an infra repository, and Meridian syncs it: the Projects pages show the project, its apps, its config errors and its sync state as the Rails app does today.

**Architecture:** The Go server gains a GitHub client behind one small interface, a runner for the unchanged `kamal-parse` Ruby script, a sync that reads GitHub first and then writes in one transaction, and an in-process scheduler in place of Solid Queue. The API grows projects and settings endpoints behind deny-by-default authentication. Next.js pages read them through `pageData` and change them through server actions.

**Tech Stack:** What phase 1 has, plus `github.com/google/go-github/v93`, `github.com/bradleyfalzon/ghinstallation/v2` (v2.19.0), Ruby 4.0 with `kamal` 2.12.0 for the parser only, `tini`, and `govulncheck` v1.10.0.

**Spec:** `contributing/specs/2026-12-01-go-nextjs-rewrite-design.md`. Read it first. This plan covers its build-order phase 2 only. The Rails code is the specification of behaviour: each task names the files it ports and the Rails tests that pin them, and `contributing/architecture.md` ("What should run comes from Git") with decisions 1 to 6, 14, 17, 44, 48 and 52 to 54 in `contributing/decisions.md` says why.

## Global Constraints

- All work is on `go-nextjs`. Nothing in `app/`, `agent/`, `db/`, `lib/`, `test/`, `Gemfile` or the Rails `Dockerfile` changes, and neither does `bin/kamal-parse`. `config/ci.rb` and `.github/workflows/ci.yml` may gain steps.
- Only the Go server opens SQLite, talks to GitHub, or runs the parser. Next.js reaches everything through `/api`.
- The schema stays the 13 Rails tables. There is no new migration in phase 2. If a task proves one unavoidable, it is an embedded SQL migration numbered after `0001` that also applies cleanly to an adopted Rails database.
- Rails wrote existing rows: datetimes are UTC text as `YYYY-MM-DD HH:MM:SS.ffffff` (`store.Time`), booleans `0`/`1`, JSON columns JSON text. Go reads and writes the same forms, including the JSON column shapes Rails wrote (`apps.roles`, `apps.accessories`, `apps.hostnames`, `apps.secret_names`, `apps.source_shas`, `projects.config_globs`, `projects.config_errors`).
- Every GitHub read happens before the one write transaction. SQLite has one writer.
- A secret value is never stored, logged, or kept longer than the request. Request logs carry method, path, status, duration and the request ID only. The GitHub token and App key never appear in a log line or an error message.
- No inline `style` attribute in `web/`; no Tailwind, component library or client state library; styles are the existing CSS files and class names.
- No new required environment variable. The GitHub variables keep their names: `GITHUB_APP_ID`, `GITHUB_APP_PRIVATE_KEY` (literal `\n` turned into newlines), `GITHUB_TOKEN`, `GITHUB_API_URL`. There is no credentials-file fallback.
- The internal token authorizes nothing. `proxy.ts` and layouts are not authentication boundaries.
- The API returns data, not sentences. Text that Git or the parser produced (a sync error, a config error's message, an event's summary) is data.
- Tests that need the parser run the real `parser/kamal-parse` with the real `kamal` gem. They are never skipped, in CI or anywhere.
- Examples and fixtures use `example.com` and documentation IP ranges only.
- Commits are small conventional commits with no attribution lines. Never push.
- Rails commands, and anything that runs Ruby, need `export PATH="/opt/homebrew/bin:$PATH"` on this machine. Tasks that need it say so.
- Check the installed Next.js version's docs (`web/node_modules/next/dist/docs`) before using a Next.js API.
- The package `server/internal/sync` shares its name with the standard library's. A file that needs both imports ours as `gitsync`.
- Go checks for every server task: `cd server && go vet ./... && $(go env GOPATH)/bin/staticcheck ./... && go test -race ./...`. Web checks for every web task: `cd web && pnpm test && pnpm typecheck && pnpm lint`.

## Review Focus

Inputs and failures a person will meet. Each has a test in the task named.

1. **A repository with hundreds of config files.** The first sync finishes, reads version files 100 to a GraphQL request, makes no request per commit, and holds no database lock while it reads GitHub. (Task 8: `TestSyncHundredsOfConfigs`, `TestGitHubIsReadBeforeTheWriteTransaction`)
2. **GitHub answers 500, or a rate limit, in the middle of a sync.** Nothing is half-written, every app stays, the project says why, and after a rate limit nothing is sent until GitHub's time. The next sync that works clears the error. (Task 7: the rate-limit tests. Task 9: `TestSyncKeepsEverythingWhenGitHubFailsMidway`)
3. **A config whose ERB prints, never returns, or leaves a process running.** Printing doesn't spoil the answer. A parse that never returns is killed at its limit and every app is kept. Nothing the config started is still running afterwards. (Task 5: `TestParseSurvivesAConfigThatPrints`, `TestParseTimesOut`, `TestParseKillsWhatAConfigLeavesRunning`. Task 8: `TestParserCrashKeepsEveryApp`. Task 16: the same inside the image, as `meridian-parse`)
4. **Two "Sync now" clicks at once, or a poll landing on a running sync.** One repository never syncs twice at the same time, the second click is not lost, and the poll is dropped. (Task 10: `TestTwoSyncNowClicksRunOneAfterTheCurrent`, `TestPollIsDroppedWhileASyncRunsOrWaits`)
5. **Meridian can't read the repository as it is set up:** it was renamed or deleted, or the App key was pasted with literal `\n`. The key works. A missing repository keeps its apps and releases, and its page says GitHub answered 404. (Task 7: `TestAppKeyWithLiteralNewlines`, `TestBadAppKey`. Task 9: `TestSyncOfAMissingRepositoryKeepsItsApps`. Task 14: the e2e test of the same)

## File Structure

```
parser/
  kamal-parse                      copy of bin/kamal-parse, unchanged
  Gemfile, Gemfile.lock            only kamal 2.12.0
server/
  tools/go.mod, go.sum             sqlc and oapi-codegen, out of the shipped module graph
  testdata/infra/                  copy of test/fixtures/files/infra/
  api/openapi.yaml                 grows: projects, settings
  cmd/meridian/main.go             wiring; `parse-check` subcommand
  cmd/fake-github/main.go          the fake GitHub as a program, for Playwright only
  internal/config/config.go        GitHub variables, parser directory and user
  internal/store/json.go           the JSON columns as Go types
  internal/store/queries/*.sql     events, projects, apps, servers, assignments, releases, secret_names, deploys, accounts
  internal/store/testdata/rails_synced.sql   a Rails-written database with a synced project
  internal/events/events.go        one audit row
  internal/kamalconfig/            runs the parser; kamalconfigtest/ helps other packages' tests
  internal/githost/githost.go      the Host interface, its types and errors
  internal/githost/github.go       GitHub: App and token modes, reads, GraphQL batches
  internal/githost/transport.go    ETags on every GET, the hold after a rate limit
  internal/githost/cache.go        a size-limited LRU
  internal/githost/githubtest/     the fake GitHub as an http.Handler
  internal/sync/glob.go            Ruby's fnmatch, config paths
  internal/sync/sync.go            a repository into the database
  internal/sync/servers.go         placeholder servers
  internal/sync/secrets.go         secret names
  internal/sync/runs.go            workflow runs into deploys
  internal/sync/syncnow.go         sync, runs, checked_at and sync_error
  internal/scheduler/scheduler.go  tickers, one sync per project, dropped polls
  internal/api/middleware.go       deny-by-default authentication, request IDs
  internal/api/projects.go         projects endpoints
  internal/api/settings.go         settings endpoints
  internal/web/supervisor.go       re-probes readiness
  internal/web/proxy.go            response-header timeout
web/
  proxy.ts                         clears the flash cookie
  lib/flash.ts, lib/flash-cookie.ts
  lib/time.ts, lib/text.ts         Rails' time_ago_in_words, pluralize, to_sentence, truncate
  lib/api/action.ts                what server actions share
  lib/api/page.ts                  404 becomes notFound()
  components/page.tsx              PageHeader, TitledSection, AlertBox, Badge, EmptyState, TimeAgo, ShortSha
  components/flash.tsx, form-errors.tsx, confirm-button.tsx
  app/(shell)/projects/            page.tsx, new/, [id]/, [id]/edit/, form.tsx, actions.ts
  app/(shell)/settings/            page.tsx, forms.tsx, actions.ts, account/page.tsx
  e2e/projects.spec.ts, settings.spec.ts, serve.sh
Dockerfile.next                    tini, Ruby, the kamal gem
script/smoke-next.sh               the parser's user, reaping, a real parse
```

---

### Task 1: Deny-by-default API authentication

Held over from phase 1's review. Today each handler looks for the session itself, so a handler that forgets is open.

**Files:**
- Modify: `server/internal/api/middleware.go`, `server/internal/api/api.go`
- Test: `server/internal/api/middleware_test.go`, `server/internal/api/api_test.go`

**Interfaces:**
- Consumes: `(auth.Signer).Verify(value string) (int64, bool)`, `(*auth.Service).ResumeSession(ctx, id int64) (auth.Session, auth.User, error)`, `auth.ErrNoSession`, `api.Deps`, `api.SessionCookie`.
- Produces:
  ```go
  // package api
  func UserFrom(ctx context.Context) (auth.User, bool)       // the signed-in user the middleware resolved
  func SessionFrom(ctx context.Context) (auth.Session, bool) // and their session
  ```
  One middleware, `authenticate`, runs last in the chain, after `withRequest`. It applies to what the Go server answers itself: the health check (`GET` or `HEAD` of `/up`) and every path under `/api/`. Every other request is the web server's and passes untouched. For a path under `/api/` it reads the `session_id` cookie, verifies it, resumes the session and puts the user and session in the request context. Then:
  - The allowlist, exact method and path, passes with or without a session: `GET /up`, `HEAD /up`, `GET /api/session`, `POST /api/session`, `DELETE /api/session`, `GET /api/first_run`, `POST /api/first_run`. `/up` never touches the database for a session.
  - Anything else with no session answers `401` with `{"error":"Not signed in."}`, before routing. So an unknown `/api/` path is `401` signed out and `404` signed in.
  - A database error while resuming answers `500` with `{"error":"Something went wrong."}` and is logged.
  - The internal token is never looked at here.
  
  Request logging changes: every response carries `X-Request-Id`. It is the request's own `X-Request-Id` when that matches `^[A-Za-z0-9-]{1,255}$`, else 16 random bytes as hex; the request passed on (to handlers and the web proxy) carries the same value. The log line gains `request_id`. `GET` and `HEAD` of `/up` write no log line.

- [ ] **Step 1: Write the failing tests** in `middleware_test.go`
  - `TestEveryRouteButTheAllowlistNeedsASession`: read `../../api/openapi.yaml`; for each path under `paths:` (a line indented two spaces that starts with `/`) and each method under it (four spaces: `get`, `post`, `put`, `patch`, `delete`), send the request with no cookie, `{name}` segments replaced by `1`, and the right `Host` and `Origin`. Every route not on the allowlist answers `401` with the body above. Every allowlisted route answers something other than that body. Later tasks add routes; this test covers them without change.
  - `TestUnknownAPIPathNeedsASession`: `GET /api/nope` is `401` signed out, and `404` with a valid cookie.
  - `TestInternalTokenIsNotAuthentication`: `GET /api/nope` with `X-Meridian-Internal` set to the token and no cookie is `401`.
  - `TestTamperedOrExpiredCookieIsSignedOut`: on `GET /api/nope`, a cookie of `garbage`, a Rails-style `abc--def`, a validly signed ID of a deleted session, and a session moved 14 days and 1 second into the past each answer `401`.
  - `TestAuthenticatePutsUserAndSessionInContext`: call the middleware around a stub handler for `GET /api/anything` with a valid cookie; inside the stub `UserFrom` returns Ada and `SessionFrom` returns her session's ID.
  - `TestPublicRoutesAnswerWithoutASession`: `GET /up` is `200`; `GET /api/first_run` is `200`; `GET /api/session` is `401` with an empty body (the handler's own answer); `POST /api/session` with a wrong password is `401` with `Try another email address or password.`; `DELETE /api/session` is `204`.
  - `TestRequestIDIsLoggedAndReturned`: a request with `X-Request-Id: abc-123` logs `request_id=abc-123` and answers with that header; one with `X-Request-Id: has spaces` or none gets a 32-character hex ID, the same in the log and the response.
  - `TestUpIsNotLogged`: after `GET /up` and `HEAD /up` the log buffer is empty; `POST /up` is logged.
- [ ] **Step 2: Run them.** `cd server && go test ./internal/api/` fails: `UserFrom` undefined.
- [ ] **Step 3: Implement `authenticate`, `UserFrom` and `SessionFrom`,** and move the handlers onto them: `GetSession` answers from `UserFrom`, `SignOut` ends the session from `SessionFrom`, and `sessionFor` goes. `TestRequestLogLine` in `api_test.go` gains the `request_id` attribute.
- [ ] **Step 4: Run the Go checks:** PASS, the phase 1 tests included.
- [ ] **Step 5: Commit** `feat(server): deny-by-default API authentication, request IDs in the log`

### Task 2: A process model for the container

Held over from phase 1's review. Go is PID 1 today and reaps nothing it did not start, so a process orphaned in the container stays a zombie. This task also takes the two carried items that live in `internal/web`.

**Files:**
- Modify: `Dockerfile.next`, `script/smoke-next.sh`, `server/internal/web/supervisor.go`, `server/internal/web/proxy.go`, `server/internal/web/testdata/child/main.go`
- Test: `script/smoke-next.sh`, `server/internal/web/supervisor_test.go`, `server/internal/web/proxy_test.go`

**Interfaces:**
- Consumes: the image and smoke script from phase 1.
- Produces:
  - The image's entrypoint is `tini` with the Go binary as its only child: `ENTRYPOINT ["/usr/bin/tini", "--"]`, `CMD ["/rails/bin/meridian"]`, `tini` from `apt`. This departs from the design's "the Go binary is the entrypoint" in one way and for one reason: something must reap orphans. The binary still supervises Next.js.
  - `rails` can end every process `meridian-parse` runs with `/usr/bin/sudo --non-interactive --user=meridian-parse /usr/bin/env kill -KILL -1`, through the `sudoers` line that already exists. Task 5 uses it after every parse.
  - ```go
    // package web
    type Supervisor struct {
        // ... as before, plus:
        Reprobe time.Duration // how often a ready child is probed again; 0 means 5 s
    }
    ```
    A ready child is probed again every `Reprobe`. Three failures in a row make `Ready()` false, logged once at warn; the next success makes it true again, logged once. The child is not restarted for this: Go cannot signal another user's process, and a child that exits is already restarted.
  - The proxy's transport has `ResponseHeaderTimeout` of 60 seconds, held in an unexported package variable the test shortens. A timeout answers `504`, `Content-Type: text/plain`, body `Meridian's web server took too long to answer. Try again.`

- [ ] **Step 1: Add the failing checks to `script/smoke-next.sh`,** before the part that stops the container:

```bash
# PID 1 is tini, so a process nobody waits for is reaped.
test "$(docker exec "$name" cat /proc/1/comm)" = tini || fail "PID 1 is not tini"
docker exec "$name" sh -c '(sh -c "sleep 1 &" &); sleep 3'
zombies="$(docker exec "$name" ps -eo stat= | grep -c '^Z' || true)"
test "$zombies" = 0 || fail "$zombies orphaned processes were not reaped"
ok "an orphaned process is reaped"

# Configs are parsed as meridian-parse. It can read neither the database nor
# Meridian's environment, and can write nowhere under /rails.
meridian_pid="$(docker exec "$name" pgrep -x meridian)"
for target in /rails/storage/production.sqlite3 /proc/1/environ "/proc/$meridian_pid/environ"; do
  if docker exec -u meridian-parse "$name" cat "$target" >/dev/null 2>&1; then fail "meridian-parse can read $target"; fi
done
for dir in /rails /rails/bin /rails/web /rails/storage; do
  if docker exec -u meridian-parse "$name" touch "$dir/smoke" >/dev/null 2>&1; then fail "meridian-parse can write under $dir"; fi
done
ok "meridian-parse cannot read the database or the environment, or write under /rails"

# rails may end everything meridian-parse runs, and nothing else.
docker exec -d -u meridian-parse "$name" sleep 600
docker exec "$name" sudo --non-interactive --user=meridian-parse /usr/bin/env kill -KILL -1 || true
sleep 1
test -z "$(docker exec "$name" pgrep -u meridian-parse || true)" || fail "a meridian-parse process survived the kill"
curl -fsS http://localhost:3900/up >/dev/null || fail "/up stopped answering after the kill"
ok "rails can end what meridian-parse runs"
```

- [ ] **Step 2: Run it.** `script/smoke-next.sh` fails at `PID 1 is not tini`.
- [ ] **Step 3: Change `Dockerfile.next`:** install `tini`, set the entrypoint and command above, and replace the comment that says there is no entrypoint. Run the script: every check passes, and `docker stop` still exits `0` in under 15 seconds.
- [ ] **Step 4: Write the failing Go tests**
  - `TestSupervisorNoticesAChildThatStopsAnswering`: the test child gains two paths, `/break` (every later request answers `500`) and `/mend` (undoes it). With `Reprobe: 50 * time.Millisecond`, after `/break` `Ready()` turns false within 2 seconds, and after `/mend` true again within 2 seconds. The child's PID is the same throughout.
  - `TestSupervisorIgnoresOneMissedProbe`: `/break`, one probe interval, `/mend`: `Ready()` never turns false.
  - `TestProxyAnswers504WhenUpstreamIsSilent`: with the timeout shortened to 100 ms and an upstream that sleeps 1 second before its headers, the answer is the `504` above within 500 ms.
- [ ] **Step 5: Run them,** see them fail, implement, run the Go checks: PASS.
- [ ] **Step 6: Commit** `build: tini is PID 1; the web server is probed again and its silence times out`

### Task 3: govulncheck, a web dependency audit, and a tools-only module

Held over from phase 1's review, with the carried item that makes `govulncheck` scan only what ships.

**Files:**
- Create: `server/tools/go.mod`, `server/tools/go.sum`
- Modify: `server/go.mod`, `server/go.sum`, `server/generate.go`, `config/ci.rb`, `.github/workflows/ci.yml`, `contributing/development.md`

**Interfaces:**
- Consumes: `sqlc` v1.31.1 and `oapi-codegen` v2.9.0, the versions `server/go.mod` pins today.
- Produces:
  - `server/tools/go.mod` (module `github.com/bigint/meridian/server/tools`) holds the two `tool` directives. `server/go.mod` has no `tool` block and none of their dependencies.
  - `server/generate.go`:
    ```go
    //go:generate go tool -modfile=tools/go.mod sqlc generate
    //go:generate go tool -modfile=tools/go.mod oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
    ```
  - `config/ci.rb` steps, in these places:
    ```ruby
    step "Server: govulncheck", "cd server && $(go env GOPATH)/bin/govulncheck ./..."   # after "Server: staticcheck"
    step "Web: audit", "cd web && pnpm audit --prod --audit-level high"                 # after "Web: install"
    ```
  - `.github/workflows/ci.yml`, after the `staticcheck` install line: `- run: go install golang.org/x/vuln/cmd/govulncheck@v1.10.0`.

- [ ] **Step 1: Move the tools.** In `server/tools`: `go mod init github.com/bigint/meridian/server/tools`, then `go get -tool github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0`. In `server`: drop both `tool` directives and run `go mod tidy`. Change `generate.go` as above.
- [ ] **Step 2: Verify.** In `server`: `go generate ./... && git diff --exit-code -- internal` is silent (the generated files did not change); `go list -m all | grep -c -e sqlc-dev -e 'oapi-codegen/v2' -e pingcap` prints `0`; `go list -m all | grep -c oapi-codegen/runtime` prints `1`; the Go checks pass.
- [ ] **Step 3: Add `govulncheck`.** `go install golang.org/x/vuln/cmd/govulncheck@v1.10.0`, add the `config/ci.rb` step and the workflow line, and add the install command to `contributing/development.md` beside `staticcheck`'s. Run `cd server && $(go env GOPATH)/bin/govulncheck ./...`: it ends with `No vulnerabilities found.` If it names a vulnerability that reaches Meridian's code, update the module it names and run again. Do not silence it.
- [ ] **Step 4: Add the web audit.** Add the step and run `cd web && pnpm audit --prod --audit-level high`: exit `0`. If it names a package, update that package. An advisory with no fixed version is the one case for an ignore, and the commit message names it.
- [ ] **Step 5: Commit** `build: tools in their own Go module; govulncheck and a web dependency audit in CI`

### Task 4: The Git side's columns, events and a Rails-written fixture

**Files:**
- Create: `server/internal/store/json.go`, `server/internal/store/queries/events.sql`, `server/internal/events/events.go`, `server/internal/store/testdata/rails_synced.sql`
- Modify: `server/sqlc.yaml`, `server/internal/store/store.go`, `server/internal/store/storetest/storetest.go`, `server/internal/store/db/` (generated)
- Test: `server/internal/store/json_test.go`, `server/internal/store/store_test.go`, `server/internal/events/events_test.go`

**Interfaces:**
- Consumes: `store.Store`, `store.Time`, `storetest.NewMigrated`, `storetest.NewFromRails`.
- Produces:
  ```go
  // package store: the JSON columns, in the shapes Rails wrote
  type Strings []string            // apps.hostnames, apps.secret_names, projects.config_globs, secret_names.apps
  type StringMap map[string]string // apps.source_shas: path to blob SHA
  type Role struct {
      Name  string   `json:"name"`
      Hosts []string `json:"hosts"`
      Proxy bool     `json:"proxy"`
  }
  type Roles []Role                // apps.roles
  type Accessory struct {
      Name    string   `json:"name"`
      Service string   `json:"service"`
      Image   string   `json:"image"`
      Hosts   []string `json:"hosts"`
      Secrets []string `json:"secrets"`
  }
  type Accessories []Accessory     // apps.accessories
  type ConfigError struct {
      Class   string  `json:"class"`
      Message string  `json:"message"`
      File    *string `json:"file"`
      Line    *int    `json:"line"`
  }
  type ConfigErrors []ConfigError  // projects.config_errors
  type Details map[string]any      // events.details

  // package events
  type Subject struct {
      Type string // the Rails model name: "Project", "App", "Account", "User"
      ID   int64
  }
  type Event struct {
      Action  string
      ActorID int64         // 0: nobody (Git, or Meridian itself)
      Subject *Subject      // nil: none
      Details store.Details // carries "summary"
      At      time.Time
  }
  func Record(ctx context.Context, q *db.Queries, e Event) error

  // package storetest
  func NewFromRailsSynced(t testing.TB) *store.Store // testdata/rails_synced.sql, migrated as an upgrade is
  ```
  Each JSON type implements `sql.Scanner` (JSON text as `string` or `[]byte`; `NULL` scans as empty) and `driver.Valuer` (compact JSON text, a `string`; a nil slice writes `[]` and a nil map writes `{}`, never `null`). `sqlc.yaml` maps each column to its type with a `column:` override, so `db.Project.ConfigGlobs` is a `store.Strings` and so on. The read pool is capped: `SetMaxOpenConns(8)` and `SetMaxIdleConns(8)`.

- [ ] **Step 1: Make the fixture.** It is a database the Rails app wrote by syncing its own fixture repository. From the repository root, with `export PATH="/opt/homebrew/bin:$PATH"`, save this as a file outside the repository (it is not committed), here called `$SCRATCH/synced.rb`:

```ruby
require "openssl"
ENV["GITHUB_APP_ID"] ||= "12345"
ENV["GITHUB_APP_PRIVATE_KEY"] ||= OpenSSL::PKey::RSA.new(2048).to_pem
require Rails.root.join("test/test_helpers/github_helper")
include WebMock::API
include GitHubHelper
WebMock.enable!
WebMock.disable_net_connect!

user = User.create!(name: "Ada", email_address: "ada@example.com", password: "correct horse battery")
Account.current.update!(location_name: "Singapore", latitude: 1.35, longitude: 103.82)
project = Project.create!(name: "Infra", repo_full_name: "example/infra", installation_id: 1, config_globs: [ "deploy/*.yml" ])
run = { id: 77, path: ".github/workflows/meridian-deploy.yml", head_sha: "c" * 40, head_branch: "main", event: "push",
  status: "completed", conclusion: "success", display_title: "deploy(web): v42",
  html_url: "https://github.com/example/infra/actions/runs/77", run_started_at: "2026-12-01T08:00:00Z", updated_at: "2026-12-01T08:05:00Z" }
stub_github_repo(project, history: { "deploy/web.production.version" => [ [ "c" * 40, "v42\n" ], [ "b" * 40, "v41\n" ] ] }, runs: [ run ])
project.sync_now
abort "sync failed: #{project.reload.sync_error}" if project.reload.sync_error
Event.record("project.created", subject: project, actor: user, summary: "Added example/infra")
```

```bash
rm -f storage/fixture.sqlite3
DATABASE_URL=sqlite3:storage/fixture.sqlite3 RAILS_ENV=test bin/rails db:schema:load
DATABASE_URL=sqlite3:storage/fixture.sqlite3 RAILS_ENV=test bin/rails runner "$SCRATCH/synced.rb"
sqlite3 storage/fixture.sqlite3 .dump > server/internal/store/testdata/rails_synced.sql
rm -f storage/fixture.sqlite3*
```

  Check the dump: 1 project, 4 apps, 5 servers, 7 assignments, 5 releases, 1 deploy, 4 secret names, 2 events, and no address but `ada@example.com`. `git status` shows only the new `.sql` file.

- [ ] **Step 2: Write the failing tests**
  - `json_test.go`, `TestJSONColumnsRoundTrip`: for each type, the Rails text scans and writes back to the same text. `Roles`: `[{"name":"web","hosts":["web-1.example.com"],"proxy":true}]`. `Accessories`: `[{"name":"db","service":"api-db","image":"postgres:17","hosts":["db-1.example.com"],"secrets":[]}]`. `ConfigErrors`: `[{"class":"Kamal::ConfigurationError","message":"servers/web/hosts: should be an array","file":"deploy/broken.yml","line":6}]` and `[{"class":"KamalConfig::Error","message":"The parser exited without a result","file":null,"line":null}]`. `StringMap`: `{"deploy/api.yml":"f2a2b7e85b903e7f3ae52e7f31d9afbe33fc425c"}`. `Strings`: `["config/deploy*.yml"]`.
  - `TestJSONColumnsWriteEmptyNotNull`: a nil `Strings`, `Roles`, `Accessories` and `ConfigErrors` each write `[]`; a nil `StringMap` and `Details` write `{}`. `Value()` returns a `string`.
  - `TestJSONColumnsScanNullAndBytes`: `nil` scans to an empty value; `[]byte` scans like `string`; `{` returns an error.
  - `TestReadsWhatRailsWrote` (package `store_test`, on `storetest.NewFromRailsSynced`), through the generated queries or `ReadDB()`:
    - the project: `ConfigGlobs == ["deploy/*.yml"]`, `LastSyncedSha` is 40 `a`s, one config error with file `deploy/broken.yml` and line `6`;
    - the app `web`, destination `production`: roles are `job` on `jobs-1.example.com` (not proxied) and `web` on `web-1.example.com` and `web-2.example.com` (proxied), `Hostnames == ["shop.example.com"]`, `SourceShas` has exactly the keys `deploy/web.yml`, `deploy/web.production.yml`, `deploy/web.production.version`;
    - the app `api`: one accessory with image `postgres:17`;
    - the secret name `KAMAL_REGISTRY_PASSWORD`: `Apps == ["api","blog","web · production","web · staging"]`;
    - the event `app.deploy.success`: `details["by"] == "Git"`;
    - a release's `committed_at` scans, though Rails wrote it without a fraction (`2026-12-01 12:49:39`).
  - `store_test.go`, `TestReadPoolIsCapped`: `ReadDB().Stats().MaxOpenConnections == 8`.
  - `events_test.go`, `TestRecordWritesTheRowRailsWrites`: recording `{Action: "project.created", ActorID: 1, Subject: &Subject{"Project", 3}, Details: {"summary": "Added example/infra"}, At: 2026-12-01 09:00:00.5 UTC}` on a store with user 1 gives a row with `actor_id = 1`, `subject_type = 'Project'`, `subject_id = 3`, `details = '{"summary":"Added example/infra"}'` and `created_at = '2026-12-01 09:00:00.500000'`.
  - `TestRecordWithoutActorOrSubject`: `ActorID: 0`, `Subject: nil`, `Details: nil` gives `NULL`, `NULL`, `NULL` and `{}`.
- [ ] **Step 3: Run them.** They fail to compile.
- [ ] **Step 4: Implement.** Write `json.go`; add the overrides and `events.sql` (one query, `CreateEvent`) and run `go generate ./...`; write `events.Record`; cap the read pool; add `NewFromRailsSynced` beside `NewFromRails`, sharing its loader.
- [ ] **Step 5: Run the Go checks:** PASS.
- [ ] **Step 6: Commit** `feat(server): the JSON columns as types, events, and a Rails-synced fixture`

### Task 5: The parser

`bin/kamal-parse` moves as it is; Go runs it exactly as `app/models/kamal_config.rb` does. Read that file and decisions 1, 2, 3 and 48 first.

**Files:**
- Create: `parser/kamal-parse`, `parser/Gemfile`, `parser/Gemfile.lock`, `server/testdata/infra/` (a copy of `test/fixtures/files/infra/`, `.kamal/secrets` included), `server/internal/kamalconfig/kamalconfig.go`, `server/internal/kamalconfig/kamalconfigtest/kamalconfigtest.go`
- Modify: `server/internal/config/config.go`, `server/cmd/meridian/main.go`, `config/ci.rb`
- Test: `server/internal/kamalconfig/kamalconfig_test.go`, `server/internal/config/config_test.go`, `server/cmd/meridian/main_test.go`

**Interfaces:**
- Consumes: `store.Roles`, `store.Accessories`, `store.Strings`, `store.ConfigError` (Task 4).
- Produces:
  ```go
  // package kamalconfig
  const Timeout = 60 * time.Second
  var PassthroughEnv = []string{"BUNDLE_PATH", "BUNDLE_WITHOUT", "BUNDLE_DEPLOYMENT", "BUNDLE_FROZEN", "BUNDLE_APP_CONFIG", "GEM_HOME", "GEM_PATH"}

  type Entry struct {
      Path        string  `json:"path"`
      Destination *string `json:"destination"` // nil: no destination
  }
  type Result struct {
      Path        string             `json:"path"`
      Destination *string            `json:"destination"`
      Service     string             `json:"service"`
      Image       string             `json:"image"`
      Roles       store.Roles        `json:"roles"`
      Accessories store.Accessories  `json:"accessories"`
      Hostnames   store.Strings      `json:"hostnames"`
      Secrets     store.Strings      `json:"secrets"`
      Labels      map[string]string  `json:"labels"`
      Error       *store.ConfigError `json:"error"` // set when this one config did not parse
  }
  type Error struct{ Message string } // the parser itself failed: nothing was parsed
  func (e *Error) Error() string

  type Runner struct {
      Dir       string              // absolute; holds kamal-parse, Gemfile and Gemfile.lock
      Ruby      string              // absolute path of ruby; "" makes every parse fail with a message
      ParseUser string              // MERIDIAN_PARSE_USER; "" runs the parse as this user
      Getenv    func(string) string // read only for PassthroughEnv
      Timeout   time.Duration       // 0 means Timeout
  }
  func (r *Runner) Parse(ctx context.Context, files map[string]string, entries []Entry) ([]Result, error) // one Result per entry, in order
  func InsideCheckout(path string) bool
  func Version(dir string) (string, error) // the kamal version in dir/Gemfile.lock, from its "    kamal (2.12.0)" line

  // package kamalconfigtest
  func Dir(t testing.TB) string                 // the repository's parser/ directory, absolute
  func Runner(t testing.TB) *kamalconfig.Runner // the real parser; t.Fatal, never t.Skip, when ruby is missing
  func Cached(t testing.TB) *CachedRunner       // the real parser, remembering results by files and entries for the test binary's life; failures are not kept
  func (c *CachedRunner) Parse(ctx context.Context, files map[string]string, entries []kamalconfig.Entry) ([]kamalconfig.Result, error)
  func (c *CachedRunner) Calls() int            // parses asked of this CachedRunner

  // package config: two more fields
  ParseUser string // MERIDIAN_PARSE_USER
  ParserDir string // MERIDIAN_PARSER_DIR, default "../parser"
  ```
  How a parse runs, each point from `KamalConfig`:
  - **Path check first.** Every key of `files` must pass `InsideCheckout`: not empty, not absolute, not starting with `~`, no NUL byte, and `path.Join("/checkout", p)` starts with `/checkout/`. Otherwise `Refusing path outside checkout: <path>` and no process starts.
  - **The parse's environment** is exactly: each `PassthroughEnv` variable that `Getenv` returns non-empty, `BUNDLE_GEMFILE=<Dir>/Gemfile`, `PATH=/usr/local/bin:/usr/bin:/bin`, `HOME=<os.TempDir()>`, `LANG=C.UTF-8`.
  - **The command** is `<Ruby> -rbundler/setup <Dir>/kamal-parse`. With `ParseUser` set, the process is `/usr/bin/sudo --non-interactive --user=<ParseUser> /usr/bin/env --ignore-environment <KEY=value …> /usr/bin/timeout --signal=KILL <seconds> <the command>`, and `sudo`'s own environment is only `PATH=/usr/bin:/bin`.
  - **Working directory** `os.TempDir()`; its own process group; stdin is the JSON `{"files": {…}, "configs": [entries]}`.
  - **Limit.** `Timeout` plus 5 seconds is the backstop: the process group is killed (`EPERM` and `ESRCH` are ignored: another user's processes are `timeout`'s to end).
  - **Output.** Stdout up to 32 MiB; of stderr only the last 64 KiB is kept. After the process exits, its pipes are given 2 seconds (`cmd.WaitDelay`) and then closed, so a child it left behind cannot hold the parse open.
  - **One at a time, across the whole server:** a package-level slot that waits on the caller's context. Without it, the sweep below would kill another parse.
  - **Sweep after every parse,** whatever its outcome: with `ParseUser`, run `/usr/bin/sudo --non-interactive --user=<ParseUser> /usr/bin/env kill -KILL -1` (environment `PATH=/usr/bin:/bin`, 5-second limit, result ignored). Without it, kill the parse's process group only. **Never run `kill -KILL -1` without a parse user: it would kill everything the developer runs.**
  - **Errors,** checked in this order, each an `*Error` with exactly this message:
    | When | Message |
    | --- | --- |
    | `Ruby` is empty | `Ruby isn't installed: Meridian needs it to read Kamal configs` |
    | the backstop fired, or the exit was a failure after at least `Timeout` | `Parsing timed out after <N> seconds` |
    | killed by a signal | `Parser was killed by signal <n>` |
    | any other failed exit | `Parser failed: <the last three lines of stderr, trimmed>` |
    | stdout is not JSON, has no `configs`, or has a different number of results than entries | `The parser exited without a result` |
  - When the caller's context ends, the parse is killed and `Parse` returns the context's error, not an `*Error`.

  `meridian parse-check [file|-]` parses one config through this runner, as `MERIDIAN_PARSE_USER` when that is set, and exits `0` after printing `Parsed config/deploy.yml with Kamal <version>: service <service>, image <image>`. With no argument the config is the one in `script/smoke_parse.rb`; with a path or `-` it is that file or stdin. A config error prints `meridian: config/deploy.yml:<line>: <message>` to stderr (no `:<line>` when there is none) and exits `1`; a parser failure prints `meridian: <message>` and exits `1`. It reads `MERIDIAN_PARSER_DIR` and `MERIDIAN_PARSE_USER` only, and finds `ruby` on its own `PATH`.

- [ ] **Step 1: Bring the parser over.** With `export PATH="/opt/homebrew/bin:$PATH"`:

```bash
mkdir parser && cp bin/kamal-parse parser/kamal-parse
mkdir -p server/testdata && cp -R test/fixtures/files/infra server/testdata/infra
printf 'source "https://rubygems.org"\n\n# Only what kamal-parse needs: Kamal, at the version the Rails app pins.\ngem "kamal", "2.12.0"\n' > parser/Gemfile
cp Gemfile.lock parser/Gemfile.lock
(cd parser && BUNDLE_GEMFILE="$PWD/Gemfile" BUNDLE_LOCKFILE="$PWD/Gemfile.lock" bundle lock && BUNDLE_GEMFILE="$PWD/Gemfile" BUNDLE_LOCKFILE="$PWD/Gemfile.lock" bundle install)
```

  Starting from the Rails lockfile keeps every gem Kamal needs at the version Rails parses with today and drops the rest. Check: `parser/Gemfile.lock` lists `kamal (2.12.0)`, no `rails`, and keeps the `aarch64-linux` and `x86_64-linux` platforms. `cmp bin/kamal-parse parser/kamal-parse` is silent and the copy is executable.

- [ ] **Step 2: Write the failing tests** in `kamalconfig_test.go`. `fixture(t)` reads `server/testdata/infra` into a map. `good(service)` returns a config that parses: `service`, `image: example/<service>`, `servers: [ web-9.example.com ]`, the fixture's `registry` and `builder`. Run them with `export PATH="/opt/homebrew/bin:$PATH"`.
  - `TestParseFixtureRepository`: entries `api`, `blog`, `broken` (no destination) and `web` with `production` and `staging`. `api`: hostnames `["api.example.com"]`, secrets `["API_TOKEN_PRODUCTION","DATABASE_URL","KAMAL_REGISTRY_PASSWORD"]`, one accessory `{db, api-db, postgres:17, ["db-1.example.com"], []}`. `web` production: hostnames `["shop.example.com"]`, role `web` on two hosts and proxied, role `job` on `jobs-1.example.com` and not. `broken`: `Error` with class `Kamal::ConfigurationError`, file `deploy/broken.yml`, line `6`, message containing `servers/web/hosts: should be an array`, and five results in entry order.
  - `TestParseSyntaxErrorInDestinationNamesThatFile`: `deploy/web.staging.yml` replaced by `"servers:\n  web:\n    - staging-1.example.com\nproxy: [unclosed\n"` gives class `Psych::SyntaxError`, that file, line `4`.
  - `TestParseCannotSeeEnvironment`: with `GITHUB_APP_ID`, `SECRET_KEY_BASE` and `MERIDIAN_CANARY` set in the test's environment and returned by `Getenv`, a config with `image: example/<%= ENV.fetch("GITHUB_APP_ID", "none") %>` and `labels: { seen: "none<%= ENV.keys.grep(/GITHUB|SECRET|MERIDIAN/).join(",") %>" }` parses to image `example/none` and label `seen` exactly `none`.
  - `TestParseSurvivesAConfigThatPrints`: `<% puts "rendering chatty"; system("echo", "from a command") %>` above `good("chatty")` parses to service `chatty`.
  - `TestParseSurvivesAFloodOfOutput`: `<% $stdout.write("x" * 5_000_000) %>` above `good("loud")` parses to service `loud`.
  - `TestParseReportsAParserThatExitsWithoutAResult`: `"<% exit!(0) %>\nservice: gone\n"` returns an `*Error` with `The parser exited without a result`.
  - `TestParseTimesOut`: `Timeout: 2 * time.Second` and `<% sleep 600 %>` return `Parsing timed out after 2 seconds` within 10 seconds.
  - `TestParseKillsWhatAConfigLeavesRunning`: `<% spawn("sleep", "86399") %>` above `good("forker")` parses within 5 seconds, and within 2 more seconds `pgrep -f "sleep 86399"` finds nothing.
  - `TestParseRunsOneAtATime`: three goroutines each parse `<% sleep 1 %>` above a good config; together they take at least 3 seconds.
  - `TestParseStopsWithItsContext`: cancel the context 200 ms into `<% sleep 600 %>`; `Parse` returns `context.Canceled` within 5 seconds.
  - `TestParseRefusesPathsOutsideCheckout`: `../x.yml`, `/etc/passwd`, `a/../../x.yml`, `~/x.yml` and `""` each return `Refusing path outside checkout: <path>`; `deploy/web.yml` and `deploy/../web.yml` pass `InsideCheckout`.
  - `TestParseWithoutRuby`: `Ruby: ""` returns the message in the table.
  - `TestCommandForTheParseUser`: for `ParseUser: "meridian-parse"`, `Dir: "/rails/parser"`, `Ruby: "/usr/local/bin/ruby"` and a `Getenv` that returns `BUNDLE_PATH=/usr/local/bundle` and `SECRET_KEY_BASE=x`, the unexported command builder returns environment `["PATH=/usr/bin:/bin"]` and argv `/usr/bin/sudo --non-interactive --user=meridian-parse /usr/bin/env --ignore-environment BUNDLE_PATH=/usr/local/bundle BUNDLE_GEMFILE=/rails/parser/Gemfile PATH=/usr/local/bin:/usr/bin:/bin HOME=<tmp> LANG=C.UTF-8 /usr/bin/timeout --signal=KILL 60 /usr/local/bin/ruby -rbundler/setup /rails/parser/kamal-parse`. Nothing in it mentions `SECRET_KEY_BASE`.
  - `TestVersionReadsTheLockfile`: `Version(kamalconfigtest.Dir(t)) == "2.12.0"`.
  - `config_test.go`, `TestLoadParser`: defaults are `ParseUser == ""` and `ParserDir == "../parser"`; both variables set are read.
  - `main_test.go`, `TestParseCheck`: `run` with `parse-check` and `MERIDIAN_PARSER_DIR` at the repository's `parser/` prints `Parsed config/deploy.yml with Kamal 2.12.0: service web, image acme/web` and returns `0`; with a path to a file holding `service: web` it returns `1` and stderr starts with `meridian: config/deploy.yml`.
- [ ] **Step 3: Run them.** They fail to compile.
- [ ] **Step 4: Implement** the runner, `kamalconfigtest`, the config fields and the subcommand.
- [ ] **Step 5: Add the CI steps** to `config/ci.rb`, before `Server: vet`. `bin/ci` runs under Bundler, which exports the Rails app's `BUNDLE_GEMFILE` and `BUNDLE_LOCKFILE`, so the install names the parser's own:

```ruby
  step "Parser: same script as Rails", "cmp bin/kamal-parse parser/kamal-parse && test \"$(grep -m1 '^    kamal (' Gemfile.lock)\" = \"$(grep -m1 '^    kamal (' parser/Gemfile.lock)\""
  step "Parser: install", "cd parser && BUNDLE_GEMFILE=$PWD/Gemfile BUNDLE_LOCKFILE=$PWD/Gemfile.lock bundle install"
```

- [ ] **Step 6: Run** the Go checks with the `PATH` above, then `bin/rubocop parser`: PASS, no test skipped.
- [ ] **Step 7: Commit** `feat(server): run kamal-parse from Go, one parse at a time, leaving nothing behind`

### Task 6: A fake GitHub

A port of `test/test_helpers/github_helper.rb` as a real HTTP server, so the real client runs against it in Go tests and in Playwright. It serves reads only; writes, pull requests, secrets and dispatches join in phase 4. It is never part of the image.

**Files:**
- Create: `server/internal/githost/githubtest/githubtest.go`, `server/cmd/fake-github/main.go`
- Test: `server/internal/githost/githubtest/githubtest_test.go`

**Interfaces:**
- Consumes: `server/testdata/infra/` (Task 5).
- Produces:
  ```go
  // package githubtest
  type Repo struct {
      Branch    string              // default "main"
      Head      string              // default 40 "a"s
      Files     map[string]string   // path to content
      History   map[string][]Commit // path to its commits, newest first
      Runs      []Run               // workflow runs, newest first
      Truncated bool                // the tree says it was cut short
  }
  type Commit struct {
      SHA         string
      Content     string    // what the file held at this commit
      Missing     bool      // the file was not there at this commit
      Author      string    // default "Ada Example"
      Message     string    // default "Change <path>\n\nDetails"
      AuthoredAt  time.Time // default: (index+1) hours before Now()
      CommittedAt time.Time // default: the same
  }
  type Run struct {
      ID           int64      `json:"id"`
      Path         string     `json:"path"`
      HeadSHA      string     `json:"head_sha"`
      HeadBranch   string     `json:"head_branch"`
      Event        string     `json:"event"`
      Status       string     `json:"status"`
      Conclusion   *string    `json:"conclusion"`
      DisplayTitle string     `json:"display_title"`
      HTMLURL      string     `json:"html_url"`
      RunAttempt   int        `json:"run_attempt"`
      RunStartedAt *time.Time `json:"run_started_at"`
      UpdatedAt    time.Time  `json:"updated_at"`
  }
  type Request struct {
      Method, Path, Query string
      Header              http.Header
      Body                []byte
  }
  type Response struct {
      Status int
      Header map[string]string
      Body   string
      Times  int // 0: until Clear
  }
  type Server struct {
      Now       func() time.Time // default time.Now
      OnRequest func(Request)    // called before each answer
  }
  func New() *Server
  func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request)
  func (s *Server) SetRepo(fullName string, repo Repo)           // replaces that repository
  func (s *Server) RemoveRepo(fullName string)                   // GitHub no longer has it
  func (s *Server) Fail(method, pathPrefix string, r Response)   // answer matching requests with r instead
  func (s *Server) Clear()                                       // forget every Fail
  func (s *Server) Requests() []Request
  func (s *Server) Count(method, pathPrefix string) int
  func FilesFromDir(dir string) (map[string]string, error)       // every file under dir, dotfiles included
  func InfraDir(t testing.TB) string                             // server/testdata/infra, absolute
  func BlobSHA(content string) string                            // git's: sha1("blob <len>\x00<content>")
  ```
  Routes, each answering JSON as GitHub does:
  | Route | Answer |
  | --- | --- |
  | `POST /app/installations/{id}/access_tokens` | `201 {"token":"ghs_test","expires_at":<Now + 1 hour>}` |
  | `GET /repos/{owner}/{name}/branches/{branch}` | `{"name","commit":{"sha":Head}}` |
  | `GET /repos/{owner}/{name}/git/trees/{sha}` | for `Head` only: `{"sha","tree":[{"path","type":"blob","mode":"100644","sha":BlobSHA,"size"}],"truncated"}` |
  | `GET /repos/{owner}/{name}/git/blobs/{sha}` | `{"content":<base64>,"encoding":"base64","sha","size"}` |
  | `GET /repos/{owner}/{name}/commits?path=&per_page=` | the first `per_page` of `History[path]`, or one commit with SHA `sha1(Head + path)`; each `{"sha","commit":{"message","author":{"name","email":"ada@example.com","date"},"committer":{"name","date"}}}` |
  | `GET /repos/{owner}/{name}/actions/runs` | `{"total_count","workflow_runs":Runs}` |
  | `POST /graphql` | for each variable `e<N>` holding `<sha>:<path>`, `f<N>` is `{"text"}` from the commit with that SHA in `History[path]` (`null` when `Missing`), else from `Files[path]`, else `null`; another repository answers `{"data":{"repository":null},"errors":[{"message":"Could not resolve to a Repository"}]}` |
  
  Every `GET` answer carries an `ETag` made from its body and answers `304` with no body to a matching `If-None-Match`. A request with no `Authorization` header is `401 {"message":"Bad credentials"}`. An unknown repository, SHA or route is `404 {"message":"Not Found"}`. Every request is recorded, failed ones too.

  `fake-github -addr 127.0.0.1:3190 -repo example/infra=server/testdata/infra` serves each `-repo` (repeatable) from its directory until it is signalled.

- [ ] **Step 1: Write the failing tests,** with a plain `net/http` client against `httptest.NewServer(New())` holding `example/infra` from `InfraDir`:
  - `TestBranchTreeAndBlob`: the branch's SHA is 40 `a`s; the tree lists the 8 fixture files, `.kamal/secrets` among them, each with `BlobSHA` of its content; the blob for `deploy/web.production.version` decodes to `v42\n`. `BlobSHA("")` is `e69de29bb2d1d6434b8b29ae775ad8c2e48c5391`.
  - `TestETag`: a second `GET` of the branch with the first's `ETag` in `If-None-Match` is `304` with an empty body; after `SetRepo` with another `Head` it is `200` with a new `ETag`.
  - `TestCommits`: a path with no history lists one commit whose SHA is `sha1(Head + path)`; with two `Commit`s in `History` it lists them in order, with the committer date from `CommittedAt`.
  - `TestGraphQL`: variables `e0` (a history commit) and `e1` (a `Missing` one) answer `f0.text` and `f1: null`; `owner`/`name` of another repository answers `errors`.
  - `TestWorkflowRuns`, `TestInstallationToken` (the expiry is in the future), `TestNeedsAuthorization`, `TestUnknownIs404`.
  - `TestFailAndRequests`: after `Fail("GET", "/repos/example/infra/branches/", Response{Status: 502, Times: 1})` the first request is `502` and the second `200`; `Count("GET", "/repos/example/infra/branches/") == 2`; `OnRequest` saw both.
- [ ] **Step 2: Run them,** see them fail, implement the package and the command, run the Go checks: PASS.
- [ ] **Step 3: Commit** `test(server): a fake GitHub that serves a directory as a repository`

### Task 7: The GitHub client

A port of `app/models/git_host.rb` and `app/models/git_host/github.rb`, reads only. Read both, and decisions 4, 44, 52, 53 and 54. The Rails tests are `test/models/git_host/github_test.rb` and `github_rate_limit_test.rb`.

**Files:**
- Create: `server/internal/githost/githost.go`, `github.go`, `transport.go`, `cache.go`
- Modify: `server/internal/config/config.go`, `server/go.mod`
- Test: `server/internal/githost/github_test.go`, `ratelimit_test.go`, `urls_test.go`, `server/internal/config/config_test.go`

**Interfaces:**
- Consumes: `githubtest` (Task 6).
- Produces:
  ```go
  // package githost
  type Repo struct {
      FullName       string // owner/name
      Branch         string
      InstallationID int64  // 0: none
  }
  type Commit struct {
      SHA, Author string
      CommittedAt time.Time // the committer's date, else the author's
      Message     string
  }
  type Entry struct{ Path, SHA string }
  type FileRef struct{ SHA, Path string } // one file at one commit
  type WorkflowRun struct {
      ID           int64
      Path         string    // .github/workflows/meridian-deploy.yml
      HeadSHA      string
      HeadBranch   string
      Event        string    // push, workflow_dispatch, …
      Status       string
      Conclusion   string    // "" until it has one
      DisplayTitle string
      HTMLURL      string
      RunStartedAt time.Time // zero: none
      UpdatedAt    time.Time
  }

  // Host is the seam between Meridian and a Git host. GitHub is the only implementation.
  type Host interface {
      HeadSHA(ctx context.Context, repo Repo) (string, error)
      WorkflowRuns(ctx context.Context, repo Repo) ([]WorkflowRun, error) // the branch's latest 20, newest first
      Tree(ctx context.Context, repo Repo, sha string) ([]Entry, error)   // blobs only
      Blob(ctx context.Context, repo Repo, sha string) (string, error)
      Commits(ctx context.Context, repo Repo, path string, limit int) ([]Commit, error) // newest first
      FilesAt(ctx context.Context, repo Repo, refs []FileRef) (map[FileRef]*string, error) // nil: not there at that commit
      RepoURL(fullName string) string
      CommitURL(fullName, sha string) string
      FileURL(fullName, ref, path string, line int) string // line 0: none
  }

  var ErrNotFound = errors.New("githost: not found")
  var ErrRateLimited = errors.New("githost: rate limited")
  type Error struct {
      Message string    // what the project's page shows
      Kind    error     // nil, ErrNotFound or ErrRateLimited
      RetryAt time.Time // set with ErrRateLimited
  }
  func (e *Error) Error() string // Message
  func (e *Error) Unwrap() error // Kind

  type Mode string
  const (ModeApp Mode = "app"; ModeToken Mode = "token"; ModeNone Mode = "none")
  type Config struct {
      AppID, PrivateKey, Token, APIURL string
  }
  func (c Config) Mode() Mode         // app when AppID and PrivateKey are set, even with a token; else token; else none
  func (c Config) WebURL() string     // where people browse: host without a leading "api.", no path
  func (c Config) GraphQLURL() string // <api>/graphql; for a path ending /v3, that suffix becomes /graphql
  func NewGitHub(c Config, now func() time.Time) *GitHub // implements Host

  // package config: four more fields
  GitHubAppID         string // GITHUB_APP_ID
  GitHubAppPrivateKey string // GITHUB_APP_PRIVATE_KEY, every literal `\n` turned into a newline
  GitHubToken         string // GITHUB_TOKEN
  GitHubAPIURL        string // GITHUB_API_URL, default "https://api.github.com/"
  ```
  Every error a `Host` method returns is an `*Error`, except the caller's context ending, which is returned as it is. Messages:
  | Case | Message |
  | --- | --- |
  | mode none | `GitHub isn't connected: set GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY, or GITHUB_TOKEN` |
  | the key does not parse | `GITHUB_APP_PRIVATE_KEY isn't an RSA private key: use the .pem file GitHub gave for the App` |
  | app mode, `InstallationID` 0 | `This project has no GitHub App installation ID: edit the project and add it` |
  | GitHub answered an error | `<METHOD> <url>: <status> - <GitHub's message>`, without ` - …` when there is none; `404` has kind `ErrNotFound` |
  | no answer | `<METHOD> <url>: <the cause>` |
  | rate limit | `GitHub's API rate limit is used up until <15:04> UTC. Meridian asks again after that.`, kind `ErrRateLimited` |
  | truncated tree | `GitHub truncated the tree of <first 7 of sha>: the repository has too many files to read` |
  | GraphQL without `data.repository` | its `errors[].message` joined with `; `, else `GitHub's GraphQL API answered without the repository` |

  How it works:
  - REST through `go-github` v93 with `BaseURL` set to `APIURL` (a trailing slash added when missing), one client per installation, or one for the token. App mode authenticates with `ghinstallation`, its `BaseURL` set too; token mode sends `Authorization: Bearer <token>`. Every call passes `github.BypassRateLimitCheck` in its context, so only the transport below decides what is held.
  - Calls: `Repositories.GetBranch`, `Actions.ListRepositoryWorkflowRuns` (branch, 20 per page), `Git.GetTree` (recursive), `Git.GetBlob` (base64 JSON, decoded), `Repositories.ListCommits` (`SHA` the branch, `Path`, `PerPage` the limit).
  - `FilesAt` posts to `GraphQLURL()` in batches of 100 distinct refs with the query Rails builds: `query($owner: String!, $name: String!, $e0: String!, …) { repository(owner: $owner, name: $name) { f0: object(expression: $e0) { ... on Blob { text } } … } }`, each `$e<N>` holding `<sha>:<path>`. No refs, no request.
  - **One HTTP transport** wraps authentication and does two things. On every `GET` it sends the last answer's `ETag` as `If-None-Match` and turns a `304` into the remembered `200`. Before every request it refuses, without sending, while a hold is in force for that installation (or for the token), and after every answer it starts one when GitHub said to stop.
  - **A hold starts** on status `429`; on `403` whose `x-ratelimit-remaining` is `0` or whose message matches `rate limit exceeded`, `secondary rate limit` or `abuse`, case-insensitively; and on any answer, a successful one included, whose `x-ratelimit-remaining` is `0`. It lasts `retry-after` seconds when that header is there; else until `x-ratelimit-reset` when the remaining is `0`; else nothing; then clamped to at least 1 minute and at most 1 hour.
  - **Caches** are in memory, least recently used out first: ETag answers up to 16 MiB in all, none over 1 MiB each; blobs by SHA up to 32 MiB. A cached blob costs no request.
  - Timeouts: 5 seconds to connect, 20 seconds for a whole request.

- [ ] **Step 1: Write the failing tests.** `newGitHub(t, cfg)` points `APIURL` at an `httptest.NewServer` of the fake and returns it with a clock the test can move.
  - `urls_test.go`, `TestURLs`, for `APIURL` empty, `https://api.github.com/`, `https://github.example.com/api/v3/`, `https://github.example.com:8443/api/v3` and `https://api.acme.ghe.com/`: `WebURL()` is `https://github.com`, `https://github.com`, `https://github.example.com`, `https://github.example.com:8443`, `https://acme.ghe.com`; `GraphQLURL()` is `https://api.github.com/graphql` (twice), `https://github.example.com/api/graphql`, `https://github.example.com:8443/api/graphql`, `https://api.acme.ghe.com/graphql`. For the default: `RepoURL("example/infra")` is `https://github.com/example/infra`, `CommitURL("acme/shop", sha)` is `https://github.com/acme/shop/commit/<sha>`, `FileURL("example/infra", "main", "deploy/web.yml", 0)` is `…/blob/main/deploy/web.yml`, and with ref 40 `b`s and line `3` it ends `/blob/<ref>/deploy/web.yml#L3`.
  - `TestModes`: token only is `token`; App ID and key with a token is `app`; App ID alone is `none`.
  - `TestTokenMode`: `HeadSHA` returns 40 `a`s, the fake saw `Authorization: Bearer ghp_test`, and no request to `/app/installations`.
  - `TestAppModeMintsOneInstallationToken`: with a generated 2048-bit key and `InstallationID: 7`, two `HeadSHA` calls make one `POST /app/installations/7/access_tokens`, whose bearer is a JWT that verifies with the key's public half and has `iss` equal to the App ID.
  - `TestAppKeyWithLiteralNewlines`: the same key with every newline written as the two characters `\n`, passed through `config.Load` and into `Config`, works the same.
  - `TestBadAppKey`, `TestNotConnected`, `TestAppModeNeedsAnInstallation`: the three messages above, exactly. The bad key's text is not in the message.
  - `TestReadsCarryETags`: the second `HeadSHA` and the second `WorkflowRuns` each send `If-None-Match`, get `304`, and return the first value.
  - `TestTreeRefusesTruncated`: the message above, for a head of 40 `7`s.
  - `TestBlobIsCachedBySHA`: two `Blob` calls, one request.
  - `TestCachesStayWithinTheirLimits`: with the unexported blob limit lowered to 1 KiB, three 600-byte blobs then the first again make four requests.
  - `TestCommitsUseTheCommitterDate`: a commit authored a day ago and committed a minute ago has `CommittedAt` a minute ago; `Author` and the whole `Message` come through.
  - `TestFilesAtBatchesByHundred`: 101 distinct refs and one duplicate make two `POST /graphql`; a `Missing` ref maps to nil; no refs make no request.
  - `TestGraphQLErrors`: the fake answering `{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}` gives that message.
  - `TestNotFound`: an unknown repository gives an `*Error` that `errors.Is` `ErrNotFound`, with `404` in its message.
  - `TestServerErrorIsAnError`: `502` gives an `*Error` with `502` in its message and a nil kind.
  - `TestARequestGitHubNeverAnswersGivesUp`: with the unexported request timeout at 200 ms and a fake that sleeps, `HeadSHA` returns an `*Error` within 2 seconds.
  - `TestErrorsNeverCarryCredentials`: with token `ghp_s3cr3t_t0ken` and a `500`, and with the App key and a `500` on the access-token route, the error text contains neither the token, the JWT, nor any line of the key.
  - `ratelimit_test.go`, ported one for one:
    - `TestHourLimitHoldsUntilReset`: `403` with remaining `0` and a reset 10 minutes away gives `ErrRateLimited` with `RetryAt` at the reset and the message above; a second call sends nothing; 10 minutes and 1 second later the request goes.
    - `TestSecondaryLimitWaitsRetryAfterOrAMinute`: `429` with `retry-after: 120` holds 2 minutes. Once they have passed, a `403` with message `You have exceeded a secondary rate limit.`, remaining `4000`, a reset 50 minutes away and no `retry-after` holds 1 minute: the reset is the hourly limit's, not this one's.
    - `TestLastRequestOfTheHourWorksThenHolds`: `200` with remaining `0` returns its value; the next call is held until the reset and sends nothing.
    - `TestHoldIsPerInstallation`: installation 1 is held; another repository on installation 1 sends nothing; installation 2 goes through.
    - `TestHoldIsClamped`: `retry-after: 5` holds 1 minute; a reset 3 hours away holds 1 hour.
  - `config_test.go`, `TestLoadGitHub`: the default API URL; a key written with literal `\n` holds real newlines and no backslash.
- [ ] **Step 2: Run them.** They fail to compile.
- [ ] **Step 3: Implement.** If the real client and the fake disagree about a response's shape, GitHub's documented shape wins: fix the fake here and say so in the commit.
- [ ] **Step 4: Run** the Go checks and `govulncheck`: PASS.
- [ ] **Step 5: Commit** `feat(server): the GitHub client, with ETags and the hold after a rate limit`

### Task 8: Sync: a repository into the database

A port of `Project::Syncable#sync` with what it calls: `App#assign_config`, `#record_config`, `App::Releases`, `Server.for_host` and `SecretName.record`. Read `app/models/project/syncable.rb`, `app/models/app.rb`, `app/models/app/releases.rb`, `app/models/release.rb`, `app/models/server.rb` and `app/models/secret_name.rb`. The cases are in `test/models/project/syncable_test.rb`, `test/models/release_test.rb` and `test/models/server_test.rb`. Workflow runs and `sync_now` are Task 9.

**Files:**
- Create: `server/internal/sync/glob.go`, `sync.go`, `servers.go`, `secrets.go`, `server/internal/store/queries/projects.sql`, `apps.sql`, `servers.sql`, `assignments.sql`, `releases.sql`, `secret_names.sql`
- Modify: `server/internal/store/db/` (generated)
- Test: `server/internal/sync/glob_test.go`, `sync_test.go`, `servers_test.go`, `helpers_test.go`

**Interfaces:**
- Consumes: `githost.Host`, `githost.Repo`, `githost.FileRef`, `*githost.Error` (Task 7); `kamalconfig.Entry`, `kamalconfig.Result`, `*kamalconfig.Error`, `kamalconfigtest.Cached` (Task 5); `githubtest` (Task 6); `store.*` JSON types and `storetest.NewFromRailsSynced` (Task 4).
- Produces:
  ```go
  // package sync
  const (
      History       = 20          // commits read per release source
      ParseRetry    = time.Minute // a head the parser failed on is tried again after 1, 2, 4… minutes
      ParseRetryMax = time.Hour
      UnsyncedAfter = 2 * time.Minute
  )
  var Kinds = []string{"static", "node", "rails", "other", "accessories"}

  type Parser interface {
      Parse(ctx context.Context, files map[string]string, entries []kamalconfig.Entry) ([]kamalconfig.Result, error)
  }
  type Syncer struct {
      Store  *store.Store
      Git    githost.Host
      Parser Parser
      Now    func() time.Time
      Log    *slog.Logger
  }
  func (s *Syncer) Sync(ctx context.Context, projectID int64, force bool) (bool, error)

  func ConfigPaths(globs, paths []string) map[string][]string // base config to its destinations, sorted; [""] when it has none
  func DestinationPath(path, destination string) string       // deploy/web.yml, staging: deploy/web.staging.yml
  func VersionPath(path, destination string) string           // deploy/web.yml, production: deploy/web.production.version; no destination: deploy/web.version
  func AppName(service, destination string) string            // "web · production", or "web"
  func Unsynced(checkedAt store.NullTime, createdAt store.Time, now time.Time) bool // not read for more than UnsyncedAfter
  func RemoveApp(ctx context.Context, q *db.Queries, appID int64) error
  func ServerForHost(ctx context.Context, q *db.Queries, host string, now time.Time) (int64, error)
  ```
  sqlc queries later tasks use: `GetProject(ctx, id) (db.Project, error)`, `ListProjects(ctx) ([]db.Project, error)` ordered by `name`, `CreateProject(ctx, db.CreateProjectParams) (db.Project, error)`, and `ListAppsByProject(ctx, projectID) ([]db.App, error)` ordered by `service, destination`. The rest are this task's to name.

  `Sync` returns `false` when there was nothing to do, `true` when it wrote. A GitHub failure returns the `*githost.Error` with nothing written. A project that no longer exists returns `false, nil`. What it does, in order:
  1. Read the project. Ask `Git.HeadSHA`. Stop with `false` when it equals `last_synced_sha` and not `force`. Stop with `false` when it equals `parse_failed_sha`, not `force`, and `synced_at` is less than `min(ParseRetry × 2^clamp(parse_failures − 1, 0, 6), ParseRetryMax)` ago.
  2. `Git.Tree`, then `ConfigPaths(config_globs, paths)`. Entries are each base with each destination, bases sorted. Files are each base and each destination file, read with `Git.Blob` by the tree's SHA.
  3. Parse, unless there are no entries. On a `*kamalconfig.Error`, write only this and return `true`: `parse_failed_sha` the head, `parse_failures` one more when the head is the same as last time and `1` otherwise, `synced_at` and `updated_at` now, `config_errors` one entry `{"class":"KamalConfig::Error","message":<message>,"file":null,"line":null}`. `last_synced_sha` does not move. Any other parser error is returned.
  4. For each result that parsed, find the project's app by `config_path` and `destination` (`""` for none), or make a new one, and take the config: `service`, `image`, `hostnames`, `roles`, `accessories`, `secret_names` (the result's secrets); `version_path` is `VersionPath` when that file is in the tree, else `NULL`; `kind` is the label `meridian.kind` when it is in `Kinds`, else `other`; `source_repo` is the label `meridian.source`, `NULL` when blank; `source_shas` maps the config, its destination file and its version file to their tree SHAs.
  5. For each such app whose `source_shas` changed or that has no release, ask `Git.Commits(path, History)` and keep the commits it has no release for. The path is the version file when there is one, else the destination file, else the config.
  6. One `Git.FilesAt` for every version file at every new commit, all apps together.
  7. **One write transaction,** which first reads the project again and writes nothing if it is gone:
     - each parsed app is inserted or updated; an app's `updated_at` moves only when a column changed;
     - its assignments become exactly one per role and host, the server from `ServerForHost`;
     - its new releases are inserted oldest first, so of two commits in one second the newer has the higher `id`. A release's `version` is the version file's text at that commit, trimmed, or the first 7 of the SHA when the app has no version file or the text is blank or missing; `message` is the commit message's first line, trimmed;
     - every app of the project that no result names is removed with `RemoveApp`. A result that failed to parse still names its app, so that app stays as the last good parse left it;
     - secret names are recorded (below);
     - the project gets `last_synced_sha`, `synced_at` and `updated_at` now, `config_errors` (the results' errors, in order), `parse_failed_sha` `NULL`, `parse_failures` `0`.

  `ConfigPaths` keeps the paths that match any glob and end in `.yml` or `.yaml`. A matched path that ends `.<destination>.yml` is a destination file when the same path with that suffix replaced by `.yml`, or else by `.yaml`, also matched; it is otherwise a config of its own. Globs match as Ruby's `File.fnmatch?(glob, path, File::FNM_PATHNAME | File::FNM_EXTGLOB)` does; write that matcher in `glob.go`, pinned by the table in Step 1.

  `ServerForHost` returns the first of: the server whose `hostname` is the host; the one whose `name` is; a server an agent made before Git named it; a new row with `name` and `hostname` the host. The third case: among servers with a `machine_id` and no assignment whose `name` or `hostname` has the host's first DNS label (never when either is an IP, matching `^[\d.:]+$`), drop those whose `name` some app's roles or accessories already list as a host; if exactly one is left, rename it (`name` and `hostname`) to the host and use it.

  `RemoveApp` deletes the app's deploys, then its releases and assignments, clears `app_id` on its placements, then deletes the app.

  Secret names, as `SecretName.record`: gather every app's `secret_names`, each trimmed and upper-cased, with the `AppName`s that use it. Leave out names that start with `GITHUB_` or do not match `^[A-Z_][A-Z0-9_]{0,127}$`. Insert a missing name; update `apps` (unique, sorted) where it differs. A recorded name nothing references any more is deleted when it has no `last_set_at` and gets `apps` `[]` when it has; one with `apps` already empty is left alone.

  No board refresh is sent from here; that arrives with `/live` in phase 5.

- [ ] **Step 1: Write the failing glob tests** in `glob_test.go`
  - `TestFnmatch`, glob, path, match:
    | Glob | Path | |
    | --- | --- | --- |
    | `config/deploy*.yml` | `config/deploy.staging.yml` | yes |
    | `config/deploy*.yml` | `config/sub/deploy.yml` | no |
    | `deploy/*` | `deploy/web.yaml` | yes |
    | `deploy/*.yml` | `deploy/a/web.yml` | no |
    | `deploy/*/*.yml` | `deploy/a/web.yml` | yes |
    | `deploy/**/*.yml` | `deploy/web.yml` | yes |
    | `deploy/**/*.yml` | `deploy/a/b/web.yml` | yes |
    | `**/deploy.yml` | `deploy.yml` | yes |
    | `**/deploy.yml` | `apps/shop/config/deploy.yml` | yes |
    | `deploy/**.yml` | `deploy/a/web.yml` | no |
    | `deploy/**` | `deploy/a/web.yml` | no |
    | `*.yml` | `deploy/web.yml` | no |
    | `deploy/{web,api}.yml` | `deploy/api.yml` | yes |
    | `deploy/{web,api}.yml` | `deploy/blog.yml` | no |
    | `deploy/*.{yml,yaml}` | `deploy/web.yaml` | yes |
    | `deploy/*.yml` | `deploy/.hidden.yml` | no |
    | `deploy/.*.yml` | `deploy/.hidden.yml` | yes |
    | `**/*.yml` | `.github/workflows/ci.yml` | no |
    | `deploy/**/web.yml` | `deploy/.a/web.yml` | no |
    | `deploy/web.y?l` | `deploy/web.yml` | yes |
    | `deploy/[wb]*.yml` | `deploy/blog.yml` | yes |
    | `deploy/[!w]*.yml` | `deploy/web.yml` | no |
    | `deploy/we\b.yml` | `deploy/web.yml` | yes |
    | `Deploy/*.yml` | `deploy/web.yml` | no |
  - `TestConfigPaths`: globs `deploy/*.yml` over `deploy/web.yml deploy/web.staging.yml deploy/web.production.yml deploy/web.eu.yml deploy/blog.yml README.md other/x.yml` give `{"deploy/blog.yml": [""], "deploy/web.yml": ["eu","production","staging"]}`. Globs `deploy/*` over `deploy/web.yml deploy/web.staging.yaml deploy/api.yaml deploy/api.eu.yml` give `{"deploy/api.yaml": ["eu"], "deploy/web.staging.yaml": [""], "deploy/web.yml": [""]}`.
  - `TestDestinationAndVersionPaths`: the three examples in the Interfaces block, and `deploy/api.yaml` with `eu` gives `deploy/api.eu.yml` and `deploy/api.eu.version`.
- [ ] **Step 2: Write the failing sync tests.** `helpers_test.go` has `newWorld(t)`: a migrated store with one project (`Infra`, `example/infra`, branch `main`, globs `deploy/*.yml`), a fake holding the fixture at head 40 `a`s, a real `githost.GitHub` in token mode against it, `kamalconfigtest.Cached`, and a clock. `good(service)` returns a config that parses: `service`, `image: example/<service>`, `servers: [ web-9.example.com ]`, and the fixture's `registry` and `builder` blocks. Run with `export PATH="/opt/homebrew/bin:$PATH"`.
  - `TestSyncRecordsWhatGitDescribes`: app names are `api`, `blog`, `web · production`, `web · staging`. `web · production` has hostnames `["shop.example.com"]`, servers `jobs-1`, `web-1` and `web-2.example.com`, assignment roles `job`, `web`, `web`. One server row is named `web-1.example.com`; none is named `db-1.example.com`. `api`'s secret names are `API_TOKEN_PRODUCTION`, `DATABASE_URL`, `KAMAL_REGISTRY_PASSWORD` and its accessory has image `postgres:17`. `last_synced_sha` is the head, and `created_at` on an app is text of 26 characters.
  - `TestSecretNames`: the fixture records four names, `KAMAL_REGISTRY_PASSWORD` with all four apps. A config with `env.tags.singapore.secret: [ "DATABASE_REPLICA_URL:SINGAPORE_REPLICA_URL" ]` records `SINGAPORE_REPLICA_URL`. A config with `secret: [ GITHUB_TOKEN, SMTP_PASSWORD ]` syncs, records `SMTP_PASSWORD` for `["ghcr"]` and no `GITHUB_TOKEN`. When a name's last reference goes, it is deleted if never set, and kept with `apps` `[]` if `last_set_at` is set.
  - `TestMeridianLabels`: `labels: { meridian.kind: node, meridian.source: acme/shop }` gives `node` and `acme/shop`; the labels removed gives `other` and `NULL`; `meridian.kind: weird` gives `other`.
  - `TestParseErrorsCarryFileAndLine`: one error, file `deploy/broken.yml`, line `6`, message containing `servers/web/hosts: should be an array`. With globs `deploy/*` and `web.staging.yml` renamed to `web.staging.yaml`, an error names `deploy/web.staging.yaml`: it was read as a config of its own.
  - `TestAConfigThatStopsParsingKeepsItsApp`: sync with two version-file commits, insert a deploy for `web · production`, break `deploy/web.production.yml` (`"servers:\n  web:\n    hosts: web-1.example.com\n"`) at a new head, sync. The errors name that file; the app still has 1 deploy, 2 releases and its three servers.
  - `TestAppsGoneFromGitAreRemoved`: `deploy/blog.yml` removed at a new head: no `blog` app, none of its releases or assignments, a placement that pointed at it has `app_id` `NULL`, and its server row is still there.
  - `TestNoConfigsMatched`: globs `nope/*.yml`: every app is removed, the parser was not called, `last_synced_sha` is the head.
  - `TestParserCrashKeepsEveryApp`: after a sync, add `deploy/gone.yml` holding `"<% exit!(0) %>\nservice: gone\n"` at head 40 `5`s. `Sync` returns `true`; 4 apps; `config_errors` is the one `KamalConfig::Error` entry with `The parser exited without a result`; `last_synced_sha` is still 40 `a`s; `parse_failures` is `1`.
  - `TestAFailedParseIsRetriedWithBackoff`: after that, `Sync` is `false` at once, `true` 61 seconds later, `false` 61 seconds after that with `parse_failures` `2`. With the file fixed at the same head, 2 minutes later it is `true`, `last_synced_sha` is 40 `5`s and `parse_failures` `0`. `force` syncs at any time.
  - `TestReleasesComeFromTheVersionFile`: history `c…` holding `v42\n` then `b…` holding `v41\n` gives `web · production` versions `v42`, `v41`, newest first. `blog`, with no version file, has one release whose version is the first 7 of its commit SHA and `version_path` `NULL`.
  - `TestVersionFilesAreReadInOneGraphQLRequest`: three commits: one `POST /graphql`, no `GET` under `/repos/example/infra/contents/`.
  - `TestAMissingOrBlankVersionFileNamesTheReleaseByItsSHA`: a `Missing` commit and one holding `"\n"` each give a 7-character version.
  - `TestTheNewestReleaseIsTheOneThatLandedLast`: `c…` authored a day ago and committed a minute ago, `b…` an hour ago: the newest by `committed_at DESC, id DESC` is `v43` from `c…`. Three commits where the two newest share a second list as `v3`, `v2`, `v1`. A release a later sync adds in that same second is newer still.
  - `TestOnlyNewCommitsBecomeReleases`: a new head with one more version commit adds one release. An app whose three source SHAs did not change makes no `commits` request in that sync.
  - `TestAnUnchangedHeadIsNotSyncedAgain`: the second `Sync` is `false` and its branch request carried `If-None-Match`; with `force` it is `true`.
  - `TestATruncatedTreeStopsTheSync`: an `*githost.Error`; still 4 apps and the old `last_synced_sha`.
  - `TestAGraphQLErrorStopsTheSync`: `Resource not accessible by integration`; `last_synced_sha` stays `NULL`.
  - `TestGitHubIsReadBeforeTheWriteTransaction`: the fake's `OnRequest` runs `Store.WriteTx` with a 1-second context on every request, and it succeeds every time.
  - `TestSyncWritesAllOrNothing`: with the unexported hook `failBeforeCommit` returning an error, `Sync` returns it and there is no app, server, assignment, release or secret name, and `last_synced_sha` is `NULL`.
  - `TestSyncHundredsOfConfigs`: a repository of 300 configs `deploy/app-000.yml` to `deploy/app-299.yml`, each `good("app-NNN")` with a version file and 3 commits of history. One `Sync` gives 300 apps and 900 releases, with at most 9 `POST /graphql`, 300 `commits` requests and no `contents` request.
  - `TestSyncOnARailsWrittenDatabase`: on `storetest.NewFromRailsSynced`, with the fake holding the fixture, the same head and the same two version commits: `Sync` is `false`; with `force` it is `true` and the counts are unchanged (4 apps, 5 servers, 7 assignments, 5 releases, 4 secret names), every app keeps its `id`, and no `commits` request was made, because the `source_shas` Rails wrote equal the ones Go computes.
  - `TestAProjectDeletedMidSync`: `OnRequest` deletes the project on the tree request; `Sync` returns `false, nil` and no app exists.
  - `servers_test.go`, from `server_test.rb`: `TestGitsHostTakesOverTheServerItsAgentMade` (a row `web-1` with a machine ID becomes `web-1.example.com`, and a second call returns the same row); `TestAPlacedServerOrAnIPIsNeverTakenOver`; `TestTwoHostsSharingAFirstLabelNeverTakeTheSameServer` (an app's roles list `web-1.sgp.example.com` and `web-1.fra.example.com`: the first takes the agent's row, the second gets a new one with no machine ID).
- [ ] **Step 3: Run them.** They fail to compile.
- [ ] **Step 4: Implement** the queries (then `go generate ./...`), `glob.go`, `sync.go`, `servers.go` and `secrets.go`.
- [ ] **Step 5: Run** the Go checks with the `PATH` above: PASS.
- [ ] **Step 6: Commit** `feat(server): sync a repository's configs, servers, releases and secret names`

### Task 9: Sync: workflow runs, and what the project remembers

A port of `Project::WorkflowRuns`, the run tracking in `app/models/deploy.rb` (`from_workflow_run`, `from_dispatch`, `track`, `record_outcome`, `stale?`), and `Project::Syncable#sync_now` with `reached_git_host` and `missed_git_host`. Read those, and decisions 14, 18 and 52. The cases are in `test/models/project/workflow_runs_test.rb`, `test/models/deploy_test.rb` and the `sync_now` tests in `syncable_test.rb`.

**Files:**
- Create: `server/internal/sync/runs.go`, `syncnow.go`, `server/internal/store/queries/deploys.sql`
- Modify: `server/internal/store/queries/projects.sql`, `server/internal/store/db/` (generated)
- Test: `server/internal/sync/runs_test.go`, `syncnow_test.go`

**Interfaces:**
- Consumes: `(*Syncer).Sync`, `AppName`, `Unsynced`, `newWorld` (Task 8); `githost.WorkflowRun`, `*githost.Error`, `githost.ErrRateLimited` (Task 7); `events.Record` (Task 4).
- Produces:
  ```go
  const WorkflowFile = "meridian-deploy.yml"
  func (s *Syncer) SyncNow(ctx context.Context, projectID int64, force bool) error
  func (s *Syncer) PollWorkflowRuns(ctx context.Context, projectID int64) error
  ```
  `SyncNow` is what the scheduler runs: `Sync`, then `PollWorkflowRuns`, then `checked_at` now and `sync_error` `NULL`. When either step returns a `*githost.Error`, it instead keeps the message, cut to 500 characters the way Rails' `truncate` does (497 and `...`), in `sync_error`, leaves `checked_at` alone, and returns `nil`. It writes and logs (one line at warn, with the repository's name and the message) only when the message differs from the one already kept. Neither write moves the project's `updated_at`. Any other error is returned.

  `PollWorkflowRuns` asks `Git.WorkflowRuns` and tracks, oldest first, the runs whose `UpdatedAt` is not before the newest it saw at the last poll of that project. That mark is kept in memory, per project; after a restart every run is tracked again, which changes nothing.

  Tracking one run:
  - Ignored unless its branch is the project's and the base name of its `Path` is `WorkflowFile`.
  - Event `workflow_dispatch`: its title is `deploy <config path> [<destination>]`; any other title is ignored. For the project's app with that config and destination, find or make the deploy at the run's head SHA; a new one has kind `redeploy`. Its version, when unset, is the app's newest release's, else the first 7 of the SHA. When the run is not the one the deploy already had, `started_at` is cleared.
  - Any other event: when the head SHA is not the project's `last_synced_sha`, `Sync` first. Then for every app of the project with a release or a deploy at that SHA, find or make the deploy there (kind `deploy`), set its release when unset, and its version when unset to the release's, else the first 7 of the SHA.
  - A deploy takes a run unless the run is stale. Stale: the deploy has another run with a higher ID; or the same run, and the run's `UpdatedAt` is before the deploy's `ci_updated_at`, or equal with a status earlier in `pending`, `queued`, `in_progress`, `completed`. Taking it sets `ci_run_id`, `ci_url`, `status` (the run's when it is one of those four, else `in_progress`), `conclusion` (`NULL` when empty), `started_at` from the run's `RunStartedAt` when unset, `finished_at` to the run's `UpdatedAt` when completed, and `ci_updated_at`. A deploy this makes has no actor.
  - When the deploy is completed and this take changed its `finished_at` or its `ci_run_id`, record an event: action `app.<kind>.<conclusion>` (`finished` when there is none), subject the app, actor the deploy's, details `summary`, `by` (the actor's display name, or `Git`), `version`, `commit` and `ci_url`, leaving out any that is empty.
  - The summary is `<what> <version> <outcome>`. What: `Deploy of <app name> at`, `Redeploy of <app name> at`, `Rollback of <app name> to`. Outcome: `succeeded` for `success`, `failed` for `failure`, `was cancelled` for `cancelled`, `timed out` for `timed_out`, else `ended: <conclusion with _ as spaces>`, or `ended: no conclusion`.

- [ ] **Step 1: Write the failing tests.** `run(id, …)` builds a `githubtest.Run` on `main` at 40 `c`s for `.github/workflows/meridian-deploy.yml`, event `push`.
  - `TestAWorkflowRunBecomesADeployAndMovesAlong`: head and one version commit at `c…` holding `v42`, and run 77 `in_progress`. After `SyncNow` there is one deploy: app `web · production`, version `v42`, run `77`, `in_progress`. With the run `completed` and `success` a minute later, another `SyncNow` makes it `completed`, `success`.
  - `TestRunsOnOtherBranchesOrOfOtherWorkflowsAreIgnored`: a run on `feature`, and one whose path is `.github/workflows/test.yml`, make no deploy.
  - `TestARunAtAHeadNotSyncedYetSyncsFirst`: after a sync, the fake moves to head `b…` with `NEW_SECRET` added to `deploy/api.yml`, and lists a run at `b…`. `PollWorkflowRuns` leaves `last_synced_sha` at `b…` and `NEW_SECRET` recorded for `["api"]`.
  - `TestALateOrReplayedRunNeverMovesADeployBack`: completed a minute ago, then the same run `in_progress` 3 minutes ago: still `completed`, `success`. Then the same run `queued` now (a re-run): `queued`, conclusion `NULL`.
  - `TestAnOlderRunNeverTakesOver`: run 12 `success`, then run 11 `failure` updated later: run `12`, `success`.
  - `TestAFinishedRunIsRecordedOnce`: a deploy Ada asked for (`actor_id` hers). Two polls of the run `in_progress` add no event. The run `completed`, `failure`, polled twice, adds one: action `app.deploy.failure`, summary `Deploy of web · production at v42 failed`, `by` `Ada`, `ci_url` the run's. A minute later the re-run, `completed` and `success`, adds one more, ending `succeeded`.
  - `TestADispatchedRunIsARedeploy`: a `workflow_dispatch` run titled `deploy deploy/web.yml production` at `e…`, `completed`, `success`: a deploy of kind `redeploy` with the newest release's version, and an event `app.redeploy.success` with `by` `Git` and a summary matching `^Redeploy of web · production at \S+ succeeded$`. A title naming no app, or not starting `deploy `, makes none.
  - `TestOutcomeSummaries`, kind, conclusion, summary for app `web` at `v1`: `deploy`, `success`, `Deploy of web at v1 succeeded`; `rollback`, `failure`, `Rollback of web to v1 failed`; `redeploy`, `cancelled`, `Redeploy of web at v1 was cancelled`; `deploy`, `timed_out`, `Deploy of web at v1 timed out`; `deploy`, `action_required`, `Deploy of web at v1 ended: action required`; `deploy`, none, `Deploy of web at v1 ended: no conclusion` with action `app.deploy.finished`.
  - `TestOnlyRunsChangedSinceTheLastPollAreTracked`: two runs polled; then the older one's status changes in the fake with its `UpdatedAt` left alone, and a second poll leaves its deploy as it was.
  - `TestSyncNowKeepsGitHubsErrorOnTheProject`: a first `SyncNow` sets `checked_at` to now and leaves `sync_error` `NULL`. 30 seconds later, with the branch answering `502`: it returns `nil`, `sync_error` contains `502`, `checked_at` has not moved, the log has one warn line; once more adds no line. 30 seconds later, working again: `sync_error` `NULL`, `checked_at` now. The project's `updated_at` is what the first call's sync left: writing `checked_at` and `sync_error` never moves it.
  - `TestSyncNowWhileRateLimitedAsksNothing`: the branch answers `403` with remaining `0`; two `SyncNow` calls make one request and `sync_error` starts `GitHub's API rate limit is used up`.
  - `TestSyncErrorIsCutAtFiveHundredCharacters`: a 600-character GitHub message is kept as 500 characters ending `...`.
  - `TestSyncKeepsEverythingWhenGitHubFailsMidway`: after a first sync, a new head with `deploy/api.yml` changed, and `GET /repos/example/infra/commits` answering `500`. `SyncNow` returns `nil`; the apps, their `source_shas` and `last_synced_sha` are as before; `sync_error` contains `500`. With that cleared and the same route answering the hour's rate limit instead: `sync_error` is the rate-limit message, and a further `SyncNow` sends nothing. With that cleared and the clock past the hold, `SyncNow` syncs to the new head and `sync_error` is `NULL`.
  - `TestSyncOfAMissingRepositoryKeepsItsApps`: after a sync, `RemoveRepo` on the fake. `SyncNow` returns `nil`; 4 apps and their releases remain; `sync_error` contains `404`.
  - `TestUnsynced`: a project created now with no `checked_at` is not unsynced; 2 minutes and 1 second later it is; after `SyncNow` it is not; 2 minutes and 1 second later it is again.
  - `TestSyncNowReturnsOtherErrors`: a cancelled context returns its error and leaves `sync_error` alone.
- [ ] **Step 2: Run them,** see them fail, implement, run the Go checks with `export PATH="/opt/homebrew/bin:$PATH"`: PASS.
- [ ] **Step 3: Commit** `feat(server): workflow runs become deploys; a project remembers when GitHub was last read`

### Task 10: The scheduler

In place of Solid Queue and `config/recurring.yml`. Read `app/jobs/project_sync_job.rb`, `project_poll_job.rb`, `reconcile_projects_job.rb` and decision 54; the cases are in `test/jobs/project_poll_job_test.rb`. The silent-agents ticker is phase 3's.

**Files:**
- Create: `server/internal/scheduler/scheduler.go`
- Modify: `server/internal/auth/auth.go`, `server/internal/store/queries/sessions.sql`, `server/internal/store/db/` (generated), `server/cmd/meridian/main.go`, `bin/dev-next`
- Test: `server/internal/scheduler/scheduler_test.go`, `server/internal/auth/auth_test.go`, `server/cmd/meridian/main_test.go`

**Interfaces:**
- Consumes: `(*gitsync.Syncer).SyncNow(ctx, projectID int64, force bool) error` (Task 9); `ListProjects` (Task 8); `githost.NewGitHub`, `githost.Config` (Task 7); `kamalconfig.Runner`, `kamalconfig.Version` (Task 5); the `config` fields from Tasks 5 and 7.
- Produces:
  ```go
  // package scheduler
  type Syncer interface {
      SyncNow(ctx context.Context, projectID int64, force bool) error
  }
  type Sessions interface {
      DeleteExpiredSessions(ctx context.Context) (int64, error)
  }
  type Scheduler struct {
      ReconcileEvery time.Duration // 30 s
      SessionsEvery  time.Duration // 1 h
      Hold           time.Duration // 30 min: the longest one sync may hold its project
      MaxConcurrent  int           // 4: syncs running at once, across projects
      // unexported: the lifetime context, the store, the syncer, the log, the per-project state
  }
  func New(ctx context.Context, st *store.Store, sync Syncer, sessions Sessions, log *slog.Logger) *Scheduler // fields set to the values above
  func (s *Scheduler) Run()                                  // reconciles at once, then on its tickers; returns when ctx has ended and every sync has stopped
  func (s *Scheduler) Poll(projectID int64)                  // the 30-second look
  func (s *Scheduler) SyncLater(projectID int64, force bool) // a sync someone asked for

  // package auth
  func (a *Service) DeleteExpiredSessions(ctx context.Context) (int64, error) // idle over IdleTimeout, or older than MaxAge
  ```
  Rules:
  - One sync at a time per project. A project is exactly one repository, and its name is unique.
  - `Poll` is dropped when a sync of that project is running or waiting. Otherwise it starts one, not forced.
  - `SyncLater` starts at once when nothing runs for the project. Otherwise it waits its turn and is never dropped; requests that arrive while one already waits join it, and the waiting sync is forced when any of them was.
  - Each sync gets a context that ends after `Hold`, so a stuck sync gives its project back.
  - At most `MaxConcurrent` syncs run at once; the rest wait for a slot, still counted as running for their project.
  - Each reconcile lists every project and `Poll`s it. Each sessions tick calls `DeleteExpiredSessions`. An error from either, or from a sync, is logged and nothing more.
  - After the context ends, `Poll` and `SyncLater` do nothing.

  `main.go` builds, in this order: the `kamalconfig.Runner` (`Dir` the absolute `ParserDir`, `Ruby` from `exec.LookPath("ruby")` or `""`, `ParseUser`, `Getenv`), the `githost.GitHub`, the `gitsync.Syncer`, and the scheduler, whose `Run` starts before the HTTP server listens and has returned before the store closes. The Kamal version comes from `kamalconfig.Version`; when the lockfile can't be read, boot logs a warning and the version is `unknown`.

- [ ] **Step 1: Write the failing tests** in `scheduler_test.go`, with a stub `Syncer` whose calls block until the test releases them and which records each call's project, `force`, deadline, and how many ran at once.
  - `TestPollIsDroppedWhileASyncRunsOrWaits`: while project 1 syncs, three `Poll(1)` start nothing; after it ends, no further sync runs. With one `SyncLater(1, false)` waiting, `Poll(1)` is dropped too.
  - `TestSyncLaterWaitsItsTurnAndIsNeverDropped`: `SyncLater(1, true)` during a poll's sync runs right after it, forced.
  - `TestTwoSyncNowClicksRunOneAfterTheCurrent`: during a sync, `SyncLater(1, true)` twice: exactly one more sync runs, forced, and the stub never saw two at once for project 1.
  - `TestForceSurvivesJoining`: during a sync, `SyncLater(1, false)` then `SyncLater(1, true)`: the one waiting sync is forced.
  - `TestDifferentProjectsSyncTogether`: projects 1 and 2 run at the same time.
  - `TestAtMostFourAtOnce`: six projects polled: the stub sees four at once, then the other two.
  - `TestASyncIsGivenThirtyMinutes`: the context a sync gets has a deadline 30 minutes away, give or take a second.
  - `TestReconcilePollsEveryProject`: three projects in the store and `ReconcileEvery` at 20 ms: each is synced, unforced, before the first tick and again after it.
  - `TestExpiredSessionsAreDeleted`: `SessionsEvery` at 20 ms: the stub `Sessions` is called.
  - `TestRunReturnsWhenItsContextEnds`: cancel during a sync: the sync's context ends, `Run` returns within a second, and a later `SyncLater` starts nothing.
  - `auth_test.go`, `TestDeleteExpiredSessions`: of three sessions (unused for 15 days; made 91 days ago and used yesterday; made today), two are deleted and it returns `2`.
  - `main_test.go`, `TestServeSyncsAProject`: with `export PATH="/opt/homebrew/bin:$PATH"`. Insert a project for `example/infra` (globs `deploy/*.yml`) into a migrated database in a temporary directory, then `run` with `MERIDIAN_DATA_DIR` there, `HTTP_PORT=0`, `GITHUB_TOKEN=ghp_test`, `GITHUB_API_URL` at a fake holding the fixture, and `MERIDIAN_PARSER_DIR` at the repository's `parser/`. Within 30 seconds the database has 4 apps and the project has a `checked_at`. Cancel: `run` returns `0`.
- [ ] **Step 2: Run them,** see them fail, implement the scheduler, the query and the wiring.
- [ ] **Step 3: Say how to sync in development.** Add to the comment at the top of `bin/dev-next`: set `GITHUB_TOKEN`, or the App's two variables, to read real repositories, and run `bundle install` in `parser/` once.
- [ ] **Step 4: Run** the Go checks with the `PATH` above: PASS.
- [ ] **Step 5: Commit** `feat(server): the scheduler: reconcile, one sync per project, expired sessions`

### Task 11: The projects API

In place of `app/controllers/projects_controller.rb` and `app/controllers/projects/syncs_controller.rb`, with the validations of `app/models/project.rb`. The cases are in `test/integration/projects_test.rb` and `project_removal_test.rb`.

**Files:**
- Create: `server/internal/api/projects.go`
- Modify: `server/api/openapi.yaml`, `server/internal/api/gen.go` (generated), `server/internal/api/api.go`, `server/internal/store/queries/projects.sql`, `server/internal/store/db/` (generated), `server/cmd/meridian/main.go`, `web/lib/api/schema.d.ts` (generated)
- Test: `server/internal/api/projects_test.go`

**Interfaces:**
- Consumes: `UserFrom` (Task 1); `events.Record` (Task 4); `GetProject`, `ListAppsByProject`, `CreateProject`, `gitsync.RemoveApp`, `gitsync.Unsynced`, `gitsync.AppName` (Task 8); `githost.Host` URL methods (Task 7); `(*scheduler.Scheduler).SyncLater` (Task 10).
- Produces: four more fields on `api.Deps`:
  ```go
  Syncs        interface{ SyncLater(projectID int64, force bool) }
  Git          githost.Host     // for links
  KamalVersion string
  Now          func() time.Time // nil means time.Now
  ```
  and these routes, each needing a session (Task 1's reflective test covers them):

  | Method and path | Request | Answers |
  | --- | --- | --- |
  | `GET /api/projects` | | `200 {"projects": [ProjectSummary]}`, ordered by name |
  | `POST /api/projects` | `ProjectInput` | `201 {"id"}`; `422 {"errors"}` |
  | `GET /api/projects/{id}` | | `200 Project`; `404` |
  | `PUT /api/projects/{id}` | `ProjectInput` | `200 {"resync": bool}`; `422`; `404` |
  | `DELETE /api/projects/{id}` | | `204`; `404` |
  | `POST /api/projects/{id}/sync` | | `202 {"repo_full_name"}`; `404` |

  - `ProjectInput`: `name`, `repo_full_name`, `default_branch` (strings), `installation_id` (integer or null), `config_globs` (array of strings), `direct_commits` (boolean). `PUT` replaces all six; the edit form always sends them all.
  - `ProjectSummary`: `id`, `name`, `repo_full_name`, `repo_url`, `apps_count` (apps whose kind is not `accessories`), `last_synced_sha`, `synced_at`, `checked_at`, `sync_error` (each nullable), `unsynced` (boolean, from `gitsync.Unsynced`), `config_errors_count`.
  - `Project`: everything in the summary, and `default_branch`, `installation_id`, `config_globs`, `direct_commits`, `last_synced_commit_url` (nullable), `kamal_version`, `config_errors` (each `file`, `line`, `message`, and `url`: `Git.FileURL` at `last_synced_sha`, or at the branch when there is none; null when the error has no file), and `apps`, ordered by service then destination (each `id`, `name`, `service`, `destination`, `config_path`, `servers_count`: hosts summed over its roles, and `hostnames`).
  - Times are RFC 3339 in UTC. `404` is `{"error":"Not found."}`. An ID that is not a number, or a body that is not JSON, is `400`.

  Saving, for both `POST` and `PUT`:
  - `config_globs` is normalised first: every item split on whitespace and commas, blanks dropped, duplicates dropped, order kept. So `["kamal/*.yml, config/deploy*.yml"]` is stored as two globs.
  - `installation_id` null or not positive is stored `NULL`. `git_host` is `github`.
  - Errors, in Rails' words and order: `name` and `default_branch` blank give `can't be blank`; `repo_full_name` blank gives both `can't be blank` and `must look like owner/name`, and one that does not match `^[\w.-]+/[\w.-]+$` gives the second; a repository another project has, compared without case, gives `has already been taken`; no globs left gives `config_globs` `can't be blank`.
  - `POST` inserts, records `project.created` (subject the project, actor the user, summary `Added <repo_full_name>`) in the same transaction, then calls `SyncLater(id, false)`.
  - `PUT` updates, records `project.updated` (summary `Updated <repo_full_name>`), and when `repo_full_name`, `default_branch`, `installation_id` or `config_globs` changed, calls `SyncLater(id, true)` and answers `resync: true`. The head has not moved, so only a forced sync reads the new settings.
  - `DELETE` removes each app with `RemoveApp`, the project's secret names and the project in one transaction, with `project.removed` (no subject, summary `Removed <repo_full_name>`).
  - `POST …/sync` calls `SyncLater(id, true)` and records nothing.

- [ ] **Step 1: Write the routes into `openapi.yaml`** and generate: `cd server && go generate ./...`, then `cd web && pnpm generate`. Each route declares `401` beside the answers above.
- [ ] **Step 2: Write the failing tests** in `projects_test.go`. The test server from `api_test.go` gains a recording `Syncs`, `Git: githost.NewGitHub(githost.Config{}, time.Now)`, `KamalVersion: "2.12.0"` and a clock; `signedIn(t)` returns Ada's cookie.
  - `TestCreateProjectSyncsIt`: `POST` with name `Homelab`, repository `example/homelab`, branch `main`, installation `7`, globs `["kamal/*.yml, config/deploy*.yml"]` is `201`. The row's globs are `["kamal/*.yml","config/deploy*.yml"]`. `Syncs` saw `(id, false)`. The newest event is `project.created` with `subject_type` `Project`, `subject_id` the new ID, `actor_id` Ada's and summary `Added example/homelab`.
  - `TestCreateProjectValidates`: each case in the list above answers `422` with exactly those messages for that field; a body of `{}` answers all four fields. No row, no event, no sync.
  - `TestRepositoryIsUniqueWithoutCase`: with `example/infra` there, `Example/Infra` is `422` `has already been taken`; updating the project itself to the same name is not.
  - `TestUpdateResyncsOnlyWhenWhatSyncReadsChanged`: a `PUT` that changes only the globs answers `resync: true` and `Syncs` saw `(id, true)`; one that changes only the name answers `false` and `Syncs` saw nothing. Both record `project.updated`.
  - `TestDeleteRemovesTheProjectAndNamesItInActivity`: on `storetest.NewFromRailsSynced` with a placement added for one app: `204`; no project, app, release, deploy, assignment or secret name remains; the placement's `app_id` is `NULL`; the 5 servers remain; the newest event has summary `Removed example/infra` and no subject.
  - `TestSyncNowIsForced`: `202` with `repo_full_name`, `Syncs` saw `(id, true)`, and no event was added.
  - `TestListProjects`: two projects come back ordered by name. On the Rails-synced store: `apps_count` `4`, and `3` once one app's kind is `accessories`; `config_errors_count` `1`; `repo_url` `https://github.com/example/infra`. `unsynced` is `false` for a project made now, and `true` when its `checked_at` is 2 minutes and 1 second before the clock.
  - `TestShowProject`: on the Rails-synced store: apps named `api`, `blog`, `web · production`, `web · staging` in that order; `web · production` has `servers_count` `3` and `destination` `production`, `blog` has `""`; the config error has `file` `deploy/broken.yml`, `line` `6` and `url` `https://github.com/example/infra/blob/<40 a's>/deploy/broken.yml#L6`; an error with no file has `url` null; `last_synced_commit_url` ends `/commit/<40 a's>`; `kamal_version` is `2.12.0`.
  - `TestProjectNotFound`: `GET`, `PUT`, `DELETE` and `POST …/sync` on `999` are `404`; `GET /api/projects/abc` is `400`.
- [ ] **Step 3: Run them,** see them fail, implement, pass the scheduler to `Deps.Syncs` in `main.go`.
- [ ] **Step 4: Run** the Go checks, and in `web` `pnpm typecheck`: PASS. `git diff --exit-code` after both generate commands is silent.
- [ ] **Step 5: Commit** `feat(server): the projects API`

### Task 12: The settings API

In place of `app/controllers/settings/accounts_controller.rb` and `users_controller.rb`, with `app/models/account.rb`, `app/models/concerns/locatable.rb` and `app/helpers/settings_helper.rb`. The cases are in `test/integration/settings_test.rb`, `test/models/account_test.rb` and `test/helpers/settings_helper_test.rb`.

**Files:**
- Create: `server/internal/api/settings.go`, `server/internal/store/queries/accounts.sql`
- Modify: `server/api/openapi.yaml`, `server/internal/api/gen.go` (generated), `server/internal/api/api.go`, `server/internal/auth/auth.go`, `server/internal/store/queries/users.sql`, `sessions.sql`, `server/internal/store/db/` (generated), `server/cmd/meridian/main.go`, `web/lib/api/schema.d.ts` (generated)
- Test: `server/internal/api/settings_test.go`, `server/internal/auth/auth_test.go`

**Interfaces:**
- Consumes: `UserFrom`, `SessionFrom` (Task 1); `events.Record` (Task 4); `githost.Config`, `githost.Mode` (Task 7); `Deps.KamalVersion`, `Deps.Now` (Task 11).
- Produces: one more field on `api.Deps`, `GitHub githost.Config`, and:
  ```go
  // package auth
  type UserUpdate struct{ Name, EmailAddress, Password string } // an empty Password keeps the current one
  func (a *Service) UpdateUser(ctx context.Context, userID, keepSessionID int64, in UserUpdate) (User, error)
  ```
  `UpdateUser` validates the email address and the password with the rules and messages `CreateFirstUser` already has (extract them so both use one copy), returning a `ValidationError`. In one transaction it updates the user and, when a password was given, hashes it and deletes every session of the user but `keepSessionID`.

  | Method and path | Request | Answers |
  | --- | --- | --- |
  | `GET /api/settings` | | `200 {"account", "user", "connections"}` |
  | `PUT /api/settings/account` | `{"location_name", "latitude", "longitude"}` | `204`; `422 {"errors"}` |
  | `PUT /api/settings/user` | `{"name", "email_address", "password"}` | `204`; `422 {"errors"}` |

  - `account`: `location_name` (string or null), `latitude`, `longitude` (numbers or null). There is always exactly one account row: the first read creates it.
  - `user`: the `User` schema phase 1 has.
  - `connections`: `{"github": {"mode": "app" | "token" | "none", "app_id": string or null}, "kamal": {"version"}}`. `app_id` is set only in app mode. Never the token or the key.
  - Account errors: `latitude` outside -90 to 90 gives `must be in -90..90`; `longitude` outside -180 to 180 gives `must be in -180..180`. A save records `settings.updated` (subject the account, summary `Updated settings`).
  - A user save records `user.updated` (subject the user, summary `Updated your account`). The password is never logged, and is in no event.

- [ ] **Step 1: Write the routes into `openapi.yaml`** and generate for both halves.
- [ ] **Step 2: Write the failing tests**
  - `TestThereIsAlwaysOneAccount`: on an empty database two `GET /api/settings` leave one row in `accounts`, with all three fields null.
  - `TestTheInstallsPlaceIsSavedAndRecorded`: `PUT` `Singapore`, `1.35`, `103.82` is `204`; `GET` shows them; the newest event is `settings.updated` with `subject_type` `Account`.
  - `TestAPlaceOffTheGlobeIsRefused`: latitude `120` is `422` with `{"errors":{"latitude":["must be in -90..90"]}}`, longitude `-181` gives its message, and the stored latitude is still null.
  - `TestANewNameKeepsThePersonSignedIn`: `PUT` name `Ada King`, the same email, password `""` is `204`; `GET /api/session` with the same cookie shows `display_name` `Ada King`; a second session of hers still works.
  - `TestANewPasswordSignsOutEverywhereElse`: with a second session, `PUT` with password `a brand new password`: the second session's cookie gets `401`, this one still works, signing in with the new password is `204` and with the old one `401`. The newest event is `user.updated`.
  - `TestUserValidates`: email `""` answers `422` with `email_address` `can't be blank`; `nope` with `is invalid`; an 11-character password with `password` `is too short (minimum is 12 characters)`; a 73-byte one with `is too long (maximum is 72 characters)`. Nothing changed in any case.
  - `TestPasswordIsNeverLoggedOrRecorded`: after a save with password `sup3r-s3cret-passw0rd`, neither the log buffer nor any `events.details` holds it.
  - `TestConnections`: with a token only, `mode` `token` and `app_id` null; with App ID `123` and a key, `app` and `123`; with nothing, `none`. `kamal.version` is `2.12.0`. The response body never contains the token or the key.
  - `auth_test.go`, `TestUpdateUserKeepsOnlyTheCurrentSession`: three sessions, a new password, `keepSessionID` the second: only the second remains. With an empty password all three remain and the digest did not change.
- [ ] **Step 3: Run them,** see them fail, implement, pass the GitHub config to `Deps.GitHub` in `main.go`.
- [ ] **Step 4: Run** the Go checks and `pnpm typecheck`: PASS; the generated files are current.
- [ ] **Step 5: Commit** `feat(server): the settings API`

### Task 13: Notices across a redirect, and the pieces pages share

Rails' flash, `app/views/shared/_flash.html.erb`, and the helpers the Projects and Settings views use from `app/helpers/application_helper.rb`. After first run the person now lands on `/projects`.

**Files:**
- Create: `web/lib/flash-cookie.ts`, `web/lib/flash.ts`, `web/components/flash.tsx`, `web/components/page.tsx`, `web/components/form-errors.tsx`, `web/components/confirm-button.tsx`, `web/lib/time.ts`, `web/lib/text.ts`, `web/lib/api/action.ts`
- Modify: `web/proxy.ts`, `web/app/(shell)/layout.tsx`, `web/app/(auth)/actions.ts`, `web/e2e/auth.spec.ts`
- Test: `web/lib/flash-cookie.test.ts`, `web/lib/time.test.ts`, `web/lib/text.test.ts`, `web/app/(auth)/actions.test.ts`, `web/e2e/auth.spec.ts`

**Interfaces:**
- Consumes: `Icon`, `IconName` (`web/components/icon.tsx`); `safeReturnTo` (`web/lib/return-to.ts`).
- Produces:
  ```ts
  // lib/flash-cookie.ts
  export const flashCookie = "flash"
  export type Flash = { id: string; notice?: string; alert?: string }
  export function parseFlash(value: string | undefined): Flash | null // null unless JSON of that shape with a notice or an alert

  // lib/flash.ts (server-only)
  export async function setFlash(message: { notice?: string; alert?: string }): Promise<void> // in a server action, before redirect()
  export async function readFlash(): Promise<Flash | null>                                    // in the shell layout

  // components/flash.tsx ("use client")
  export function FlashMessages(props: { flash: Flash | null }): React.ReactNode

  // components/page.tsx (server components)
  export function PageHeader(props: { title: string; meta?: React.ReactNode; children?: React.ReactNode }): React.ReactNode // children are the actions
  export function TitledSection(props: { title: string; count?: number; children: React.ReactNode }): React.ReactNode
  export function AlertBox(props: { tone?: "warn" | "bad"; title?: string; children: React.ReactNode }): React.ReactNode
  export function Badge(props: { tone?: "ok" | "warn" | "bad"; mono?: boolean; tooltip?: string; children: React.ReactNode }): React.ReactNode
  export function EmptyState(props: { title: string; icon?: IconName; children?: React.ReactNode }): React.ReactNode
  export function TimeAgo(props: { time: string | null | undefined }): React.ReactNode
  export function ShortSha(props: { sha: string }): React.ReactNode // <code>, the first 7

  // components/form-errors.tsx
  export function ErrorSummary(props: { errors?: Record<string, string[]>; labels: Record<string, string> }): React.ReactNode
  export function FieldErrors(props: { errors?: Record<string, string[]>; name: string }): React.ReactNode

  // components/confirm-button.tsx ("use client")
  export function ConfirmButton(props: { message: string; className?: string; children: React.ReactNode }): React.ReactNode // a submit button that asks first

  // lib/time.ts
  export function timeAgoInWords(from: Date, to: Date): string // Rails' time_ago_in_words
  export function longTime(time: Date): string                 // "December 01, 2026 08:37", UTC

  // lib/text.ts
  export function pluralize(count: number, singular: string): string // "1 parse error", "2 parse errors"
  export function toSentence(items: string[]): string                // "a", "a and b", "a, b, and c"
  export function truncate(text: string, length: number): string     // at most length characters, the last three "..."
  export function parameterize(text: string): string                 // "Parse errors" to "parse-errors"

  // lib/api/action.ts: what server actions share, moved out of app/(auth)/actions.ts
  export type FormState = { error?: string; errors?: Record<string, string[]>; values?: Record<string, string> }
  export const tryAgain = "Something went wrong. Try again."
  export function field(form: FormData, name: string): string
  export async function attempt<T>(call: () => Promise<T>): Promise<T | null>
  export function bodyOf(error: unknown): Record<string, unknown> | null
  export function signInAgain(path: string): never // redirect to /session/new?return_to=<safeReturnTo(path)>
  ```
  **The flash design.** A notice is one cookie, `flash`, holding JSON `{id, notice?, alert?}`; `id` is a fresh `crypto.randomUUID()`, and each message is cut to 500 characters.
  - `setFlash` writes it with `Path=/`, `SameSite=Lax`, `Max-Age=60`, and `Secure` when the request's `x-forwarded-proto` is `https`. It is not `HttpOnly`: it holds a sentence the page is about to show, and the page must be able to clear it.
  - The shell layout calls `readFlash()` and renders `<FlashMessages key={flash?.id ?? "none"} flash={flash} />` as the first thing in `<main>`, where Rails renders `shared/_flash`. A notice is `AlertBox` with no tone; an alert is `AlertBox` with tone `bad`.
  - It is cleared twice over, because there are two ways to arrive. Without JavaScript the action answers `303` and the browser makes a `GET`: `proxy.ts` deletes the cookie on the response of any `GET` it lets through that carried one. With JavaScript, Next.js renders the redirect's target inside the action's own response and drops that render's `Set-Cookie` (`node_modules/next/dist/server/app-render/action-handler.js`, `createRedirectRenderResult`), so `FlashMessages` deletes the cookie itself when it mounts: `document.cookie = "flash=; Max-Age=0; Path=/"`.
  - Layouts are not rendered again on a client-side navigation, so `FlashMessages` remembers the pathname it appeared on and renders nothing once `usePathname()` is another.
  - The cookie is not signed. Whoever can set a cookie for Meridian's host can show a sentence in its alert box, escaped as text.

  **The pieces,** each the markup its Rails helper writes; read the helper before writing the component:
  - `PageHeader`: `page_header`. `TitledSection`: `titled_section`, with `id` and `aria-labelledby` `section-<parameterize(title)>`.
  - `AlertBox`: `alert_box`. The icon is `info`, `warn` or `bad`; `role` is `alert` for `bad`, else `status`.
  - `Badge`: `badge`, with `data-tooltip` when given. `EmptyState`: `empty_state`.
  - `TimeAgo`: `time_ago`. With no time, `<span class="txt-faint">never</span>`; else `<time datetime="<ISO 8601>" data-tooltip="<longTime>"><words> ago</time>`, measured from the server's clock.
  - `ErrorSummary`: `shared/_errors`: nothing without errors, else an `AlertBox` with tone `bad`, title `Please fix <pluralize(n, "problem")>`, and one `<li>` per message as `<label> <message>`.
  - `FieldErrors`: `field_errors`: `<p class="field__error">` holding the field's messages joined by `toSentence`, with no label.
  - `ConfirmButton`: a `type="submit"` button whose click asks `window.confirm(message)` and cancels the submit on no, as `data-turbo-confirm` does. Without JavaScript it submits without asking, as the Rails page does.

- [ ] **Step 1: Write the failing unit tests**
  - `flash-cookie.test.ts`: `parseFlash` returns the object for `{"id":"a","notice":"Saved."}` and for one with only `alert`; null for `undefined`, `""`, `not json`, `[]`, `{"id":"a"}`, `{"notice":"x"}` (no id) and `{"id":"a","notice":5}`.
  - `time.test.ts`, seconds between the two dates and the words: `0` and `29`, `less than a minute`; `30` and `89`, `1 minute`; `90`, `2 minutes`; `2669`, `44 minutes`; `2670` and `5369`, `about 1 hour`; `5370`, `about 2 hours`; `86369`, `about 24 hours`; `86370` and `151169`, `1 day`; `151170`, `2 days`; `2591969`, `30 days`; `2592000`, `about 1 month`; `3887970`, `about 2 months`; `5183970`, `2 months`; `17280000`, `7 months`; `31536000`, `about 1 year`; `40176000`, `over 1 year`; `57456000`, `almost 2 years`. Minutes are the seconds divided by 60 and rounded; from 525,600 minutes on, the years are that many whole, and the remainder decides `about` (under 131,400), `over` (under 394,200) or `almost` one more. `longTime(2026-12-01T08:37:33Z)` is `December 01, 2026 08:37`.
  - `text.test.ts`: the examples in the Interfaces block; `truncate` of 600 characters to 500 is 497 and `...`, and a shorter text is unchanged; `parameterize("Configs found")` is `configs-found`.
  - `app/(auth)/actions.test.ts`: `firstRun` on `201` sets the flash `{notice: "Welcome. Add your infra repository to begin."}` and redirects to `/projects`. The other tests pass unchanged with the helpers imported from `lib/api/action.ts`.
- [ ] **Step 2: Run** `pnpm test`: the new tests fail.
- [ ] **Step 3: Implement** the files above. `app/(auth)/actions.ts` imports its helpers from `lib/api/action.ts` and behaves as before, but for where first run lands.
- [ ] **Step 4: Name the exception in `web/proxy.ts`.** Above the sign-in redirect, a comment: `web/AGENTS.md` forbids building an absolute URL from `request.url`, which behind the Go proxy is `127.0.0.1:3001`; here it is safe because Next.js sends a redirect made in the proxy file as a path relative to the request, so the browser never sees that host.
- [ ] **Step 5: Change the e2e test** `first run creates the one user, then closes` in `auth.spec.ts`: it lands on `/projects`; `Welcome. Add your infra repository to begin.` is visible in an element with `role="status"`; the browser context has no `flash` cookie; clicking `Board` in the sidebar leaves no such text; going back to `/projects` and reloading leaves none either. Save the storage state after these. `/first_run` then lands on `/`, as before.
- [ ] **Step 6: Run** the web checks and `pnpm e2e`: PASS.
- [ ] **Step 7: Commit** `feat(web): notices across a redirect, and the pieces the pages share`

### Task 14: The Projects pages

`/projects`, `/projects/new`, `/projects/:id` and `/projects/:id/edit`, from `app/views/projects/`. Same elements, class names, labels and copy; read each view before writing its page.

**Files:**
- Create: `web/app/(shell)/projects/page.tsx`, `new/page.tsx`, `[id]/page.tsx`, `[id]/edit/page.tsx`, `form.tsx`, `actions.ts`, `web/e2e/projects.spec.ts`
- Modify: `web/lib/api/page.ts`, `web/e2e/serve.sh`
- Test: `web/app/(shell)/projects/actions.test.ts`, `web/lib/api/page.test.ts`, `web/e2e/projects.spec.ts`

**Interfaces:**
- Consumes: the routes of Task 11 through `api()`; `pageData`; everything Task 13 produces; `fake-github` (Task 6).
- Produces:
  ```ts
  // app/(shell)/projects/actions.ts ("use server")
  export async function createProject(prev: FormState, form: FormData): Promise<FormState>
  export async function updateProject(id: number, prev: FormState, form: FormData): Promise<FormState>
  export async function removeProject(id: number): Promise<void>
  export async function syncProject(id: number): Promise<void>
  ```
  `pageData` gains one case: a `404` calls `notFound()`. A page whose `[id]` is not all digits calls `notFound()` without asking the API.

  What the actions send and say:
  - The body is `name`, `repo_full_name`, `default_branch`, `installation_id` (the field as a whole number, or null when blank or not one), `config_globs` (one item: the field as typed; the API splits it), `direct_commits` (the checkbox is checked).
  - `createProject` on `201`: notice `Project added. Syncing now.`, to `/projects/<id>`.
  - `updateProject` on `200`: notice `Project saved. Syncing now.` when `resync`, else `Project saved.`, to `/projects/<id>`.
  - `removeProject` on `204`: notice `Project removed. Nothing in Git was changed.`, to `/projects`.
  - `syncProject` on `202`: notice `Syncing <repo_full_name>.`, to `/projects/<id>`.
  - `422` returns `{errors, values}` with every field kept. `401` is `signInAgain` to the page the form is on. `404` is `notFound()`. Anything else: the form actions return `{error: tryAgain, values}`; `removeProject` and `syncProject` set the alert `tryAgain` and go back to `/projects/<id>`.
  - `updateProject`, `removeProject` and `syncProject` are bound to the ID with `.bind(null, id)`. An ID is not a secret.

  The pages:
  - **Titles:** `Projects · Meridian`, `Add project · Meridian`, `<name> · Meridian`, `Edit <name> · Meridian`.
  - **`/projects`:** header `Projects`, meta `A project is one Git repository that holds Kamal configs.`, action `Add project` with the `plus` icon. Table columns `Project`, `Repository`, `Apps`, `Synced`, `Problems`. Synced is the short SHA when there is one, then `TimeAgo` of `synced_at`. Problems are badges, `–` when none: `✕ Can't read GitHub` (bad, tooltip the error cut to 200) with a `sync_error`; else, when `unsynced`, `Not read for <timeAgoInWords(checked_at)>` or `Not read yet` (warn); and `✕ <pluralize(n, "parse error")>` (bad) with config errors. No rows: `No projects yet.`
  - **`/projects/:id`:** header the name, meta the repository as a link to `repo_url`, actions `Sync now` (a form on `syncProject`) and `Edit`. `Add CI workflow` is phase 4's and is left out. With a `sync_error`, the bad alert titled `Meridian can't read this repository from GitHub`, the error in `<p data-sync-error>`, and the Rails view's second paragraph. Else, when `unsynced`, the warn alert titled `Meridian hasn't read this repository from GitHub for <words>` (or `… yet`), with the body `Its sync isn't finishing. Meridian's log says why.`: there is no `/jobs` page to point at. Then the `Repository` facts, `Parse errors` (count; each error's `file:line` in `<code>`, a `view` link to its `url`, its message; inside `<ul data-config-errors>`; or the empty state `No parse errors`, `Every config parsed with Kamal <kamal_version>.`), and `Configs found` (count; the table; `No configs matched.`). An app's name links to `/apps/<id>`.
  - **The form** (`form.tsx`, a client component on `useActionState`, used by both pages): fields `name`, `repo_full_name`, `default_branch`, `installation_id`, `config_globs`, `direct_commits`, with the Rails view's labels, hints, placeholder, `required` and `autofocus`. A new project starts with branch `main` and config paths `config/deploy*.yml`. The submit reads `Create Project` or `Update Project`; `Cancel` goes to `/projects` or the project. `ErrorSummary` labels: `Name`, `Repo full name`, `Default branch`, `Installation`, `Config globs`.
  - **`/projects/:id/edit`:** header `Edit <name>` with `Remove project`, a `ConfirmButton` of class `btn btn--danger` in a form on `removeProject`, asking `Remove this project from Meridian? Nothing in Git changes.`

  `e2e/serve.sh` also builds `fake-github`, starts it on `127.0.0.1:3190` with `-repo example/infra=<repository>/server/testdata/infra`, and gives Meridian `GITHUB_API_URL=http://127.0.0.1:3190/`, `GITHUB_TOKEN=e2e-token` and `MERIDIAN_PARSER_DIR=<repository>/parser`. It runs Meridian as a child, not with `exec`, and stops both when it is signalled or exits. It needs `ruby` on `PATH` and `parser/`'s gems installed.

- [ ] **Step 1: Write the failing unit tests.** `actions.test.ts`, with the API, `next/navigation` and `@/lib/flash` mocked as `app/(auth)/actions.test.ts` mocks them: one test for each line under "What the actions send and say", asserting the body sent (`config_globs: ["kamal/*.yml, config/deploy*.yml"]`; `installation_id: null` for `""` and for `abc`, `7` for `"7"`), the flash set and the redirect. `page.test.ts`: `pageData` on `404` calls `notFound()`.
- [ ] **Step 2: Run** `pnpm test`: they fail.
- [ ] **Step 3: Build** the pages, the form and the actions, and change `serve.sh`.
- [ ] **Step 4: Write the e2e spec** `projects.spec.ts`: serial, `test.use({ storageState: userState })`, `test` and `expect` from `./fixtures`. It signs in zero times. A helper reloads the page until an expectation holds, for up to 30 seconds: nothing pushes a finished sync to the page until phase 5.
  - `adding a project syncs it and shows its apps`: `/projects` says `No projects yet.`; `Add project`; fill `Infra`, `example/infra`, config paths `deploy/*.yml`; `Create Project`. The URL matches `/projects/\d+$` and `Project added. Syncing now.` shows. Soon the `Configs found` table lists `api`, `blog`, `web · production`, `web · staging`.
  - `a config error shows its file and line`: `[data-config-errors] code` reads `deploy/broken.yml:6`, its message contains `servers/web/hosts: should be an array`, and `view` links to `http://127.0.0.1:3190/example/infra/blob/<40 a's>/deploy/broken.yml#L6`.
  - `the list shows each project's sync state`: on `/projects` the `Infra` row has Apps `4`, the code `aaaaaaa`, and the badge `✕ 1 parse error`.
  - `a notice shows once, without JavaScript too`: in a context with `javaScriptEnabled: false` and the saved state, `Sync now` shows `Syncing example/infra.`, and a reload does not.
  - `a form with problems says so and keeps what was typed`: a new project with repository `nope` shows the summary `Please fix 1 problem` with `Repo full name must look like owner/name`, the field error `must look like owner/name`, and the name field still filled.
  - `editing the config paths syncs again`: `Edit`, config paths `deploy/blog.yml`, `Update Project`: `Project saved. Syncing now.`, and soon the table lists only `blog`. Then changing only the name shows `Project saved.`
  - `a repository GitHub doesn't have says so`: a project for `example/gone` soon shows `Meridian can't read this repository from GitHub` with `404` in `[data-sync-error]`, and `/projects` shows `✕ Can't read GitHub` on its row.
  - `removing a project asks first`: on its edit page `Remove project` raises a dialog reading `Remove this project from Meridian? Nothing in Git changes.`; accepted, the URL is `/projects`, `Project removed. Nothing in Git was changed.` shows, and the project is not listed. Remove `example/gone` this way and leave `Infra`.
  - `a project that isn't there is a 404`: `/projects/99999` and `/projects/abc` each answer `404` with the not-found page.
- [ ] **Step 5: Run** the web checks, then `pnpm e2e` with `export PATH="/opt/homebrew/bin:$PATH"`: PASS.
- [ ] **Step 6: Commit** `feat(web): the Projects pages`

### Task 15: The Settings page

`/settings`, from `app/views/settings/accounts/show.html.erb`, `_connection.html.erb` and `app/helpers/settings_helper.rb`. Read them first.

**Files:**
- Create: `web/app/(shell)/settings/page.tsx`, `forms.tsx`, `actions.ts`, `account/page.tsx`, `web/e2e/settings.spec.ts`
- Test: `web/app/(shell)/settings/actions.test.ts`, `web/e2e/settings.spec.ts`

**Interfaces:**
- Consumes: the routes of Task 12; `pageData`; Task 13's pieces, `setFlash` and `lib/api/action.ts`.
- Produces:
  ```ts
  // app/(shell)/settings/actions.ts ("use server")
  export async function saveAccount(prev: FormState, form: FormData): Promise<FormState>
  export async function saveUser(prev: FormState, form: FormData): Promise<FormState>
  ```
  - `saveAccount` sends `location_name` as typed, and `latitude` and `longitude` as numbers, null when blank. A value that is not a number returns `{errors: {<field>: ["is not a number"]}, values}` without calling the API. On `204`: notice `Settings saved.`, to `/settings`.
  - `saveUser` sends `name`, `email_address` and `password`. On `204`: notice `Account saved.`, to `/settings`. Its `values` never hold the password.
  - For both: `422` returns `{errors, values}`; `401` is `signInAgain("/settings")`; anything else, an unreachable API included, returns `{error: tryAgain, values}`. Each form shows `error` in an `AlertBox` with tone `bad` above its fields.

  The page, titled `Settings · Meridian`:
  - Left, two forms. **`Where Meridian runs`**: the Rails view's paragraph, and `Place` (placeholder `Singapore`), `Latitude` (`type="number"`, `step="any"`, -90 to 90, placeholder `1.35`), `Longitude` (-180 to 180, placeholder `103.82`); submit `Save`. `ErrorSummary` labels: `Location name`, `Latitude`, `Longitude`. **`Your account`**: `Name`, `Email` (`required`, `autocomplete="email"`), `New password` (`autocomplete="new-password"`, `minlength` 12, `maxlength` 72, never filled in) with the hint `Leave blank to keep the current one. A new password signs you out everywhere else.`; submit `Save account`. Labels: `Name`, `Email address`, `Password`.
  - Right, the **`Connections`** card, one row each as `_connection.html.erb` writes it. GitHub, icon `git_host`, by `mode`:
    | Mode | Badge | Detail |
    | --- | --- | --- |
    | `token` | `Token`, no tone | A personal access token from `GITHUB_TOKEN`. A GitHub App limits access to the repositories you pick. |
    | `app` | `App <app_id>`, ok | Signed in as the App from `GITHUB_APP_ID` and its private key. |
    | `none` | `Not connected`, bad | Set `GITHUB_TOKEN`, or `GITHUB_APP_ID` and `GITHUB_APP_PRIVATE_KEY`. |
    
    Each variable's name is in `<code>`. Kamal, icon `kamal`: the version in a mono badge, detail `Reads your configs here, and runs your deploys in CI.` Footer: `Read from the environment, never stored. See Environment.`, the last word a link of class `link` to `https://meridian.yoginth.com/reference/environment`.
  - `/settings/account`, the Rails URL of the same page, redirects to `/settings`.

- [ ] **Step 1: Write the failing unit tests** in `actions.test.ts`: `saveAccount` sends `{location_name: "Singapore", latitude: 1.35, longitude: 103.82}`, and nulls for blanks; `abc` as a latitude returns `is not a number` and calls nothing; `204` sets `Settings saved.` and redirects to `/settings`. `saveUser` on `422` returns the errors with `values` holding `name` and `email_address` and no `password`; on `204` sets `Account saved.`
- [ ] **Step 2: Run** `pnpm test`: they fail. Build the page, the forms and the actions.
- [ ] **Step 3: Write the e2e spec** `settings.spec.ts`, from the saved state, zero sign-ins, `test` and `expect` from `./fixtures`. It never changes the password: `shell.spec.ts` signs in with it afterwards.
  - `the account name changes`: name `Ada King`, `Save account`: `Account saved.` shows and the account button is labelled `Account: Ada King`. Then set it back to `Ada`.
  - `where Meridian runs is saved`: `Singapore`, `1.35`, `103.82`, `Save`: `Settings saved.`, and after a reload the three fields hold them.
  - `connections say how GitHub is reached and which Kamal reads configs`: the GitHub row's badge is `Token`; the Kamal row's is `2.12.0`.
  - `the old settings address still works`: `/settings/account` ends at `/settings`.
- [ ] **Step 4: Run** the web checks and `pnpm e2e` with the `PATH` above: PASS.
- [ ] **Step 5: Commit** `feat(web): the Settings page`

### Task 16: The image, the smoke script, CI, and the whole suite green

**Files:**
- Modify: `Dockerfile.next`, `Dockerfile.next.dockerignore`, `script/smoke-next.sh`, `config/ci.rb` (only if Step 5 finds a step out of order)
- Test: `script/smoke-next.sh`, `bin/ci`

**Interfaces:**
- Consumes: `parser/` (Task 5); `meridian parse-check` (Task 5); `tini` and the smoke checks (Task 2); every spec in `web/e2e/`.
- Produces: one image with the Go binary, Node for Next.js, and Ruby with the `kamal` gem for the parser only. In it:
  - `MERIDIAN_PARSER_DIR=/rails/parser`, and `BUNDLE_DEPLOYMENT=1`, `BUNDLE_PATH=/usr/local/bundle`, `BUNDLE_WITHOUT=development:test`, which the runner passes through.
  - `/rails/parser` and `/usr/local/bundle` are owned by root and readable by all.
  - No `fake-github`.

- [ ] **Step 1: Add the failing checks to `script/smoke-next.sh`,** after Task 2's and before the container is stopped:

```bash
# A real parse, as meridian-parse, sealed off from Meridian.
kamal="$(grep -m1 '^    kamal (' parser/Gemfile.lock | tr -d ' kamal()')"
out="$(docker exec "$name" meridian parse-check)"
test "$out" = "Parsed config/deploy.yml with Kamal $kamal: service web, image acme/web" || fail "parse-check said: $out"
ok "the image parses a Kamal config with Kamal $kamal"

config() {
  printf '%s\n' "$1" 'service: web' "image: $2" 'servers:' '  - web-1.example.com' \
    'registry:' '  server: ghcr.io' '  username: acme' '  password:' '    - KAMAL_REGISTRY_PASSWORD' 'builder:' '  arch: amd64'
}
seen='<%= [ ("db" if File.readable?("/rails/storage/production.sqlite3")), ("env" if File.readable?("/proc/1/environ")), ("write" if File.writable?("/rails") || File.writable?("/rails/parser")) ].compact.join("-").then { |s| s.empty? ? "sealed" : s } %>'
out="$(config '' "acme/uid-<%= Process.uid %>-$seen" | docker exec -i "$name" meridian parse-check -)"
grep -q 'image acme/uid-1001-sealed$' <<<"$out" || fail "the parse was not sealed: $out"
ok "a config's ERB runs as UID 1001 and can reach neither the database, the environment nor /rails"

config '<% Process.detach(spawn("sleep", "600", pgroup: true)) %>' acme/web | docker exec -i "$name" meridian parse-check - >/dev/null
sleep 1
test -z "$(docker exec "$name" pgrep -u meridian-parse || true)" || fail "a process a config started outlived the parse"
ok "nothing a config starts outlives its parse"

for dir in /rails/parser /usr/local/bundle; do
  if docker exec -u meridian-parse "$name" touch "$dir/smoke" >/dev/null 2>&1; then fail "meridian-parse can write under $dir"; fi
done
if docker exec "$name" sh -c 'command -v fake-github || test -e /rails/bin/fake-github' >/dev/null 2>&1; then fail "the fake GitHub is in the image"; fi
ok "the parser's files are read-only to it, and the fake GitHub is not in the image"
```

- [ ] **Step 2: Run it.** It fails: the image has no Ruby.
- [ ] **Step 3: Change `Dockerfile.next`.**
  - `ARG RUBY_VERSION=4.0.10` at the top, the version the Rails `Dockerfile` and `.ruby-version` name.
  - A new stage `parser`, `FROM docker.io/library/ruby:$RUBY_VERSION-slim`, with `build-essential`, and `BUNDLE_DEPLOYMENT=1 BUNDLE_PATH=/usr/local/bundle BUNDLE_WITHOUT=development:test`. It copies `parser/Gemfile` and `parser/Gemfile.lock`, runs `bundle install`, and removes `"${BUNDLE_PATH}"/ruby/*/cache`.
  - The final stage becomes `FROM docker.io/library/ruby:$RUBY_VERSION-slim`, so Ruby and its libraries come from the image built for them. Node comes as one file: `COPY --from=web /usr/local/bin/node /usr/local/bin/node`. The `userdel --remove node` goes, since this base has no such user; `rails`, `meridian-parse` and `meridian-web` keep UIDs 1000, 1001 and 1002. `apt` installs `procps`, `sudo` and `tini` as before. If `node` then fails to start for want of a shared library, install that library with `apt` and name it in the commit.
  - `COPY --from=parser /usr/local/bundle /usr/local/bundle`, `COPY parser/ /rails/parser/`, and the four variables above join the `ENV` block.
  - The `server` and `web` stages do not change. `fake-github` is not built in any stage.
  - `Dockerfile.next.dockerignore` gains `!/parser/`.
- [ ] **Step 4: Run** `script/smoke-next.sh`: every check passes, phase 1's and Task 2's included: the web server still runs as UID 1002, and `docker stop` still exits `0`.
- [ ] **Step 5: Run `bin/ci`** with `export PATH="/opt/homebrew/bin:$PATH"`: every step is green, the Rails ones included. The Playwright suite runs its files in name order (`auth`, `projects`, `settings`, `shell`) with one worker; `auth.spec.ts` and `shell.spec.ts` make every sign-in there is, five from `127.0.0.1`, inside the server's ten per three minutes. If a step fails only because of where it sits in `config/ci.rb`, move it and say why in the commit.
- [ ] **Step 6: Check what must not have changed.** `git diff main -- agent app db lib test Gemfile Dockerfile` is empty; `cmp bin/kamal-parse parser/kamal-parse` is silent; `git status` is clean after `bin/ci`.
- [ ] **Step 7: Commit** `build: Ruby and the kamal gem in the image, for the parser only`

## Parity

Each Rails test this phase ports, and the test that replaces it. A Rails test is deleted only at cutover.

| Rails test | Replaced by |
| --- | --- |
| `test/models/project/syncable_test.rb` | `server/internal/sync/sync_test.go`, `glob_test.go`, `syncnow_test.go`; `kamalconfig_test.go` for the environment and printing cases |
| `test/models/project/workflow_runs_test.rb` | `sync/runs_test.go`; `githost/github_test.go` for the ETag case |
| `test/models/deploy_test.rb`, the run-tracking tests | `sync/runs_test.go`. `state_label`, `active` and `unclaimed?` wait for phase 4 |
| `test/models/release_test.rb` | `sync/sync_test.go`, `TestTheNewestReleaseIsTheOneThatLandedLast` |
| `test/models/server_test.rb`, the `for_host` tests | `sync/servers_test.go`. Staleness waits for phase 3 |
| `test/models/git_host/github_test.rb` | `githost/urls_test.go`, `github_test.go`. The dispatch test waits for phase 4 |
| `test/models/git_host/github_rate_limit_test.rb` | `githost/ratelimit_test.go`, `sync/syncnow_test.go` |
| `test/jobs/project_poll_job_test.rb` | `scheduler/scheduler_test.go` |
| `test/models/event_test.rb` | `events/events_test.go`. `actor_name` waits for the Activity page in phase 3 |
| `test/models/account_test.rb`, `test/integration/settings_test.rb`, `test/helpers/settings_helper_test.rb` | `api/settings_test.go`, `web/e2e/settings.spec.ts`. `located?` waits for the map in phase 3 |
| `test/integration/projects_test.rb`, `project_removal_test.rb`, the project lines of `pages_test.rb` | `api/projects_test.go`, `web/e2e/projects.spec.ts` |
| `test/test_helpers/github_helper.rb`, `kamal_parse_cache.rb` | `githost/githubtest`, `kamalconfig/kamalconfigtest` |

## Done when

- `bin/ci` and `script/smoke-next.sh` pass on `go-nextjs`.
- With `bin/dev-next` and `GITHUB_TOKEN` set: first run lands on Projects with the welcome notice; adding an infra repository shows its apps within seconds; a config broken in Git shows its error with file and line within a minute; Sync now, edit and remove work; Settings saves.
- `MERIDIAN_DATA_DIR` pointed at a copy of a Rails-written database with a synced project: the Projects pages show its apps, and the next sync adds no duplicate app, server or release.
- In the image, PID 1 is `tini`; a config parses as `meridian-parse`, which can't read the database or `/proc/1/environ` or write under `/rails`; nothing a config starts outlives its parse; there is no fake GitHub.
- `cmp bin/kamal-parse parser/kamal-parse` is silent.
- `git diff main -- agent app db lib test Gemfile Dockerfile` is empty.

## Decisions made in this plan

Where the Rails behaviour was ambiguous or the design silent. Each can be overruled.

1. **Sync is serialized per project, not per repository name.** A project is one repository and the name is unique, so it is the same lock without reading the name first.
2. **Sync requests that arrive while one waits join it.** Rails queued a job per request; one more sync after the current one reads the same Git, and it is forced if any request was.
3. **At most four syncs run at once, and one may hold its project for 30 minutes.** Four is near Rails' job pool; 30 minutes is `ProjectSyncJob::HOLD`.
4. **The workflow-run mark is in memory.** After a restart the last 20 runs are tracked again, which changes nothing.
5. **No board refresh is sent from sync or from a tracked run.** There is no `/live` until phase 5.
6. **`githost.Host` and the fake have reads only.** Writes, pull requests, secrets and dispatches arrive with the actions in phase 4.
7. **ETags are applied by one HTTP transport to every `GET`, and blobs are also cached by SHA.** "An ETag on every read" then needs no per-call code, and an unchanged blob costs no request at all. Limits: 16 MiB and 32 MiB.
8. **App mode with no installation ID on the project is refused with its own message,** not sent to GitHub to fail as a 404.
9. **GitHub's errors read `<METHOD> <url>: <status> - <message>`,** close to what Octokit wrote, so a `sync_error` reads much as it did before an upgrade.
10. **One new optional variable, `MERIDIAN_PARSER_DIR`,** default `../parser`; the image sets it. Ruby is found on the server's own `PATH`.
11. **`parser/Gemfile.lock` starts from the Rails lockfile,** so the parser's gems are the versions Rails parses with today.
12. **A `meridian parse-check` subcommand** does what `script/smoke_parse.rb` did, and lets the smoke test prove the sandbox from inside a real parse. Run beside a live server, its sweep can kill a parse in flight, which that sync retries.
13. **Without a parse user, survivors are killed by process group only.** `kill -1` as the developer would end their session. A process that leaves its group survives there; in the image none does.
14. **The parser's stderr is kept to its last 64 KiB and its stdout to 32 MiB,** so a config that floods output cannot exhaust memory.
15. **The Kamal version shown comes from `parser/Gemfile.lock`,** read once at boot, with no Ruby process.
16. **An app's `updated_at` moves only when a column changed,** as a Rails `save!` behaves.
17. **Go keeps writing six fraction digits for a whole second,** where Rails writes none. Both read back, and they sort the same but for an exact tie, which `id` breaks.
18. **Update endpoints are `PUT` with the whole form,** not `PATCH`: the page is the only client, and a partial body could not tell "clear the installation ID" from "leave it".
19. **The flash cookie is readable by the page, lasts 60 seconds, and is not signed.** It must be cleared by the page when JavaScript made the redirect; it holds only a sentence.
20. **Field errors under a field read as Rails renders them,** without the label, unlike phase 1's first-run form. The two can be brought together at cutover.
21. **Settings reuses first run's email and password messages,** which differ from Rails in two places: a blank email says only `can't be blank`, and a password over 72 bytes says `is too long (maximum is 72 characters)`.
22. **The "not read" warning says `Its sync isn't finishing. Meridian's log says why.`** There is no `/jobs` page to link.
23. **Apps on a project's page link to `/apps/<id>`.** The `12-web-production` form comes with the Apps pages in phase 3; Rails answers both.
24. **`/settings/account` redirects to `/settings`.**
25. **A ready web server is probed every 5 seconds and is not ready after three misses.** It is not restarted for that: Go cannot signal it.
26. **The proxy waits 60 seconds for response headers,** longer than any API call a page waits on, and then answers `504`.
27. **The request ID is the incoming `X-Request-Id` when well-formed,** as Rails took it, so kamal-proxy's ID follows a request through.
28. **`pnpm audit` fails at `high`.** High and critical advisories in what ships are worth stopping a merge for; lower ones are read, not gated.
29. **`govulncheck` covers `server/` only.** The agent has no dependencies; it joins at cutover with the rest of `bin/ci`.
30. **The final image is built on `ruby:4.0.10-slim` with Node's one binary copied in,** not the reverse: Ruby needs its shared libraries, Node does not.
31. **`time_ago_in_words` is ported without Rails' leap-day correction** for spans over a year.
32. **The sign-in rate limit still keys on a client-supplied `X-Forwarded-For` on a LAN install,** as Rails does. Phase 1 carried the question; this plan leaves the behaviour alone.

## Carried into phase 3

1. `.github/workflows/ci.yml` has still never run with the jobs phases 1 and 2 added. Someone with push rights pushes the branch and watches it.
2. The `(shell)/[...rest]` placeholder answers every unknown path with `200`. It must be gone by cutover.
3. Board refreshes on a finished sync, a moved deploy and an unsynced project wait for `/live`.
4. The silent-agents ticker joins the scheduler.
5. App links take the `12-web-production` form.

## Carried into phase 3

Phase 2 is built on `go-nextjs`, reviewed task by task and as a whole by four parallel reviewers, and its final fixes are in. These were held over. Items 1 to 3 touch phase 3's own area; the rest are small and can land whenever their file is next touched.

1. **The board refresh for unsynced projects.** `ReconcileProjectsJob` also called `Board.refresh_everywhere_later` when a project was unsynced. There is no board until phase 3, and no live refresh until phase 5.
2. **`/api%2F…` passes the authentication gate** (it checks the decoded path) and is proxied to Next.js. That fails closed for the Go API, so `web/` must never define a route under `/api`. A 404 for `%2F` under `/api` is three lines in `authenticate`.
3. **The panic value from a sync is logged as is.** It comes from repository content or GitHub's answers; the token travels in a header, so it should never appear, but nothing redacts it.
4. **Parser:** a fork bomb that hits the parse user's process limit could make the sweep's `exec` fail (it is now logged, and the sweep runs before each parse too); consider `--pids-limit` on the container. Without a parse user (development), children an escaped Ruby starts in Meridian's own process group are not killed.
5. **`keptMessage` strips `user:pass@` from URLs in a `sync_error` only up to the first `/`**, so a password containing `/` would be partly kept.
6. **A project Rails saved with more than 100 config globs** cannot be saved through Go until it is trimmed.
7. **The web server that is only slow** shows "Meridian is starting" once re-probing marks it not ready; it deserves its own message.
8. **The settings forms re-seed their fields** from a failed submit's values even after a later success (not seen in practice); `Number()` accepts `0x10`-style coordinates that a number input cannot produce.
9. **The e2e specs depend on `auth.spec.ts` running first** (the saved storage state); a Playwright setup project with `dependencies` would let one spec run alone. The settings spec's `finally` restores may not run after a test timeout; an `afterAll` with a fresh context would.
10. **Test-only gaps** listed in the phase 2 ledger: missing cases for a few validation branches, the fake GitHub's looser corners (GraphQL resource header, commit dates, tree ordering), timing-sensitive supervisor tests, and slow API tests from bcrypt cost 12.
11. **`.github/workflows/ci.yml` and `dependabot.yml`** have run on GitHub only for phase 1's changes; phase 2's steps (the parser bundle, govulncheck, the smoke job with Ruby) first run when this phase is pushed.
