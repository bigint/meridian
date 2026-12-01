# Go and Next.js rewrite, phase 1: skeleton. Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Go server that boots on a new or Rails-written database, signs a person in and runs first run, with a Next.js app that renders the shell, all in one image.

**Architecture:** The Go binary `meridian` is the entrypoint. It owns SQLite, sessions and the JSON API under `/api`, starts the Next.js standalone server as a child on `127.0.0.1:3001`, and reverse-proxies every other path to it. Next.js pages are server components that call the API over loopback with the user's cookie and an internal token.

**Tech Stack:** Go 1.27 (`net/http`, `log/slog`, `crypto/hkdf`), `modernc.org/sqlite`, `sqlc`, `oapi-codegen`, `golang.org/x/crypto/bcrypt`. Next.js (current stable, App Router), TypeScript strict, `pnpm`, `openapi-typescript` with `openapi-fetch`, `lucide-react`, Vitest, Playwright.

**Spec:** `contributing/specs/2026-12-01-go-nextjs-rewrite-design.md`. Read it first. This plan covers its build-order phase 1 only; phases 2 to 6 get their own plans.

## Global Constraints

- All work happens on the branch `go-nextjs`. `main` and the Rails app are not changed, except `config/ci.rb` and `.github/workflows/ci.yml` in Task 9.
- `agent/` is not touched.
- New code lives in `server/` (Go module `github.com/bigint/meridian/server`, `go 1.27`) and `web/`.
- Only the Go server opens SQLite. The Next.js server reaches data only through `/api`.
- The database file is `production.sqlite3` in `MERIDIAN_DATA_DIR`. The image sets that to `/rails/storage`.
- Rails wrote existing rows. Datetimes are UTC text as `YYYY-MM-DD HH:MM:SS.ffffff`, booleans are `0` and `1`, JSON columns are JSON text. Go reads and writes the same forms.
- No inline `style` attribute anywhere in `web/`. The Content Security Policy allows scripts only from the same origin or with the request's nonce.
- No new required environment variable. `SECRET_KEY_BASE` and `MERIDIAN_URL` stay required.
- No Tailwind, no component library, no client state library. Styles are the existing CSS files and class names.
- A password is never logged. Request logs carry method, path, status and duration only.
- Commits are small conventional commits (`feat(server): …`, `feat(web): …`, `test(server): …`), with no attribution lines.
- Before using a Next.js API, check the installed version's docs. This plan assumes Next.js 16 or later, where the request interceptor file is `proxy.ts` (`middleware.ts` before 16) and `cookies()` is async.

## Review Focus

Inputs the spec implies and a person will meet. Each has a test in the task named.

1. **A password over 72 bytes.** bcrypt refuses it. Sign-in answers "wrong password" and first run answers a field error, never a 500. (Task 3)
2. **A tampered, malformed or Rails-signed `session_id` cookie.** The person is signed out and sent to sign in, never a 500. (Tasks 3 and 4)
3. **A `Host` header that isn't `MERIDIAN_URL`'s host.** Refused with `403`, except `/up`, which kamal-proxy calls by IP address. (Task 4)
4. **A `return_to` that leaves the site,** such as `//evil.example` or `https://evil.example`. Sign-in goes to `/` instead. (Task 6)
5. **The Next.js child is down or still starting.** `/up` answers `503`, a page request answers `502` with a plain message, `/api` keeps working, and the child is started again. (Task 8)

## File Structure

```
server/
  go.mod
  sqlc.yaml
  api/openapi.yaml               the contract for /api
  cmd/meridian/main.go           wiring, the `setup-code` subcommand
  internal/config/config.go      environment to Config
  internal/store/store.go        open SQLite, write and read handles
  internal/store/time.go         Rails' datetime text form
  internal/store/migrate.go      embedded migrations, adopting a Rails database
  internal/store/migrations/0001_schema.sql
  internal/store/queries/users.sql, sessions.sql
  internal/store/db/             sqlc output, committed
  internal/store/testdata/rails.sql   a database the Rails app wrote
  internal/auth/keys.go          HKDF keys, setup code, cookie signer
  internal/auth/auth.go          users, sessions, first run
  internal/auth/limiter.go       sign-in rate limit
  internal/api/gen.go            oapi-codegen output, committed
  internal/api/api.go            handlers
  internal/api/middleware.go     host, HTTPS, origin, session, logging
  internal/web/supervisor.go     starts and restarts the Next.js child
  internal/web/proxy.go          reverse proxy to it
web/
  package.json, next.config.ts, tsconfig.json, proxy.ts
  start.mjs                      runs the standalone server, exits when stdin closes
  app/layout.tsx                 html, theme attribute, styles
  app/styles/*.css               copies of app/assets/stylesheets/*.css
  app/healthz/route.ts           readiness for the supervisor
  app/(auth)/layout.tsx, session/new/page.tsx, first_run/page.tsx, actions.ts
  app/(shell)/layout.tsx, page.tsx, actions.ts
  components/icon.tsx, sidebar.tsx, topbar.tsx, theme-switch.tsx, tooltips.tsx
  lib/api/schema.d.ts            openapi-typescript output, committed
  lib/api/server.ts              the server-side API client
  lib/return-to.ts
  e2e/*.spec.ts, e2e/serve.sh
Dockerfile.next                  the new image, beside the Rails Dockerfile until cutover
bin/dev-next                     runs the Go server and `next dev` together
```

---

### Task 1: Go module, config and store

**Files:**
- Create: `server/go.mod`, `server/internal/config/config.go`, `server/internal/store/store.go`, `server/internal/store/time.go`
- Test: `server/internal/config/config_test.go`, `server/internal/store/time_test.go`, `server/internal/store/store_test.go`

**Interfaces:**
- Produces:
  ```go
  // package config
  type Config struct {
      URL           *url.URL   // MERIDIAN_URL
      HTTPS         bool       // URL.Scheme == "https"
      SecretKeyBase string     // SECRET_KEY_BASE
      DataDir       string     // MERIDIAN_DATA_DIR, default "storage"
      Port          string     // PORT, default "3000"
      LogLevel      slog.Level // MERIDIAN_LOG_LEVEL, else RAILS_LOG_LEVEL, default info
      Version       string     // MERIDIAN_VERSION, default "dev"
      WebDir        string     // MERIDIAN_WEB_DIR; empty means don't start the child
      WebUser       string     // MERIDIAN_WEB_USER; empty means run it as this user
      InternalToken string     // MERIDIAN_INTERNAL_TOKEN, else 32 random bytes as hex
  }
  func Load(getenv func(string) string) (Config, error)
  func (c Config) DatabasePath() string // DataDir + "/production.sqlite3"

  // package store
  const RailsTime = "2006-01-02 15:04:05.000000"
  type Time struct{ time.Time }     // sql.Scanner and driver.Valuer, always UTC
  type NullTime struct{ Time Time; Valid bool }
  type Store struct{ /* one write *sql.DB (max 1 conn), one read *sql.DB */ }
  func Open(ctx context.Context, path string) (*Store, error)
  func (s *Store) Close() error
  func (s *Store) Ping(ctx context.Context) error
  func (s *Store) ReadDB() *sql.DB
  func (s *Store) WriteTx(ctx context.Context, fn func(tx *sql.Tx) error) error
  ```

- [ ] **Step 1: Create the branch and the module**

```bash
git switch -c go-nextjs
mkdir -p server && cd server && go mod init github.com/bigint/meridian/server
```

- [ ] **Step 2: Write the failing config tests** in `config_test.go`

  - `TestLoadRequiresURLWithHost`: `MERIDIAN_URL` unset, and `"https://"`, both return an error whose text contains `MERIDIAN_URL must be the address Meridian is reached at`.
  - `TestLoadRequiresSecretKeyBase`: unset returns an error naming `SECRET_KEY_BASE`.
  - `TestLoadDefaults`: with only the two required variables, `Port == "3000"`, `DataDir == "storage"`, `Version == "dev"`, `LogLevel == slog.LevelInfo`, `len(InternalToken) == 64`, and `DatabasePath() == "storage/production.sqlite3"`.
  - `TestLoadHTTPS`: `https://meridian.example.com` gives `HTTPS == true`; `http://localhost:3000` gives `false`.
  - `TestLoadLogLevelFallsBackToRails`: `RAILS_LOG_LEVEL=debug` alone gives `slog.LevelDebug`; with `MERIDIAN_LOG_LEVEL=warn` too, `slog.LevelWarn`.

- [ ] **Step 3: Run them.** `cd server && go test ./internal/config/` fails to compile.
- [ ] **Step 4: Implement `config.Load` and `DatabasePath`.** Run again: PASS.

- [ ] **Step 5: Write the failing time tests** in `time_test.go`

```go
func TestTimeScansRailsText(t *testing.T) {
    var got Time
    if err := got.Scan("2026-11-25 17:31:44.142479"); err != nil { t.Fatal(err) }
    want := time.Date(2026, 11, 25, 17, 31, 44, 142479000, time.UTC)
    if !got.Equal(want) { t.Fatalf("got %v", got) }
}

func TestTimeWritesRailsText(t *testing.T) {
    loc := time.FixedZone("IST", 5*3600+1800)
    v, _ := Time{time.Date(2026, 11, 25, 23, 1, 44, 142479000, loc)}.Value()
    if v != "2026-11-25 17:31:44.142479" { t.Fatalf("got %v", v) }
}
```

  Also `TestTimeScansWithoutFraction` (`"2026-11-25 17:31:44"` scans), `TestNullTimeScansNull` (`nil` gives `Valid == false`).

- [ ] **Step 6: Implement `Time` and `NullTime`.** Run `go test ./internal/store/ -run Time`: PASS.

- [ ] **Step 7: Write the failing store test** `TestOpenIsWALWithOneWriter` in `store_test.go`: open in `t.TempDir()`, assert `PRAGMA journal_mode` is `wal`, `PRAGMA foreign_keys` is `1`, `PRAGMA busy_timeout` is `5000`, and that `WriteTx` rolls back when `fn` returns an error.

- [ ] **Step 8: Implement `Open`, `Close`, `Ping`, `ReadDB`, `WriteTx`** with `modernc.org/sqlite` (driver name `sqlite`). Write transactions begin with `BEGIN IMMEDIATE`. Run `go test -race ./internal/...`: PASS.

- [ ] **Step 9: Commit**

```bash
git add server && git commit -m "feat(server): config and SQLite store"
```

### Task 2: Schema, migrations and adopting a Rails database

**Files:**
- Create: `server/internal/store/migrate.go`, `server/internal/store/migrations/0001_schema.sql`, `server/internal/store/testdata/rails.sql`
- Test: `server/internal/store/migrate_test.go`

**Interfaces:**
- Consumes: `store.Open`, `(*Store).WriteTx`.
- Produces:
  ```go
  const LastRailsVersion = "20261130120000" // newest entry in Rails' schema_migrations
  const LastRailsRelease = "v0.1.9"         // the release that ships it
  var ErrOlderRails = errors.New("database is from an older Meridian")
  func Migrate(ctx context.Context, s *Store) error
  ```
  `Migrate` keeps its own table, `meridian_migrations(version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`.

- [ ] **Step 1: Make the fixture a Rails-written database.** From the repository root, with the project's Ruby:

```bash
rm -f storage/fixture.sqlite3
DATABASE_URL=sqlite3:storage/fixture.sqlite3 RAILS_ENV=test bin/rails db:schema:load
DATABASE_URL=sqlite3:storage/fixture.sqlite3 RAILS_ENV=test bin/rails runner 'u = User.create!(name: "Ada", email_address: "ada@example.com", password: "correct horse battery"); u.sessions.create!(user_agent: "fixture", ip_address: "192.0.2.1")'
sqlite3 storage/fixture.sqlite3 .dump > server/internal/store/testdata/rails.sql
sqlite3 storage/fixture.sqlite3 .schema > /tmp/rails-schema.sql
rm storage/fixture.sqlite3
```

  `RAILS_ENV=test` matters: that environment has only the primary database, so the development cache and queue databases are left alone. Check that `rails.sql` holds `ada@example.com` and no other address, and that its `schema_migrations` rows end at `20261130120000`.

- [ ] **Step 2: Write `0001_schema.sql`** from `/tmp/rails-schema.sql`: every `CREATE TABLE` and `CREATE INDEX` for the 13 application tables, exactly as Rails wrote them. Leave out `schema_migrations`, `ar_internal_metadata` and `sqlite_sequence`.

- [ ] **Step 3: Write the failing tests** in `migrate_test.go`. A helper `loadSQL(t, s, "testdata/rails.sql")` executes the dump.

  - `TestMigrateCreatesSchemaInEmptyDatabase`: after `Migrate`, `sqlite_master` lists exactly these tables besides `meridian_migrations`: `accounts, agent_tokens, apps, assignments, deploys, events, placements, projects, releases, secret_names, servers, sessions, users`.
  - `TestMigrateAdoptsLastRailsRelease`: load the fixture, `Migrate` returns nil, `users` still has 1 row, `meridian_migrations` has version `1`, and `schema_migrations` is unchanged.
  - `TestMigrateRefusesOlderRails`: load the fixture, `DELETE FROM schema_migrations WHERE version = '20261130120000'`, then `Migrate` returns an error that `errors.Is(err, ErrOlderRails)` and whose text contains `upgrade to v0.1.9 first`.
  - `TestMigrateIsIdempotent`: `Migrate` twice on each of the two databases above returns nil and changes nothing.
  - `TestFreshSchemaMatchesRails`: the sorted `sql` column of `sqlite_master` for the 13 tables and their indexes is equal between a fresh migrated database and the fixture.

- [ ] **Step 4: Run them.** `go test ./internal/store/ -run Migrate` fails: `Migrate` undefined.
- [ ] **Step 5: Implement `Migrate`.** Migrations are embedded with `embed.FS` and run in order inside `WriteTx`. A database that has `schema_migrations` is a Rails database: compare `MAX(version)` with `LastRailsVersion`, then record migration 1 as applied without running it.
- [ ] **Step 6: Run** `go test -race ./internal/store/`: PASS.
- [ ] **Step 7: Commit** `feat(server): migrations that adopt the last Rails release's database`

### Task 3: Users, sessions and first run

**Files:**
- Create: `server/sqlc.yaml`, `server/internal/store/queries/users.sql`, `server/internal/store/queries/sessions.sql`, `server/internal/store/db/` (generated), `server/internal/auth/keys.go`, `server/internal/auth/auth.go`, `server/internal/auth/limiter.go`
- Test: `server/internal/auth/keys_test.go`, `server/internal/auth/auth_test.go`, `server/internal/auth/limiter_test.go`

**Interfaces:**
- Consumes: `store.Store`, `store.Time`, `store.Migrate`.
- Produces:
  ```go
  // keys.go
  func DeriveKey(secret, info string, n int) []byte // HKDF-SHA256, no salt
  func SetupCode(secret string) string              // hex of DeriveKey(secret, "meridian first run", 10): 20 characters
  type Signer struct{ /* key = DeriveKey(secret, "meridian session cookie", 32) */ }
  func NewSigner(secret string) Signer
  func (s Signer) Sign(sessionID int64) string           // "<id>.<base64url(HMAC-SHA256(key, id))>"
  func (s Signer) Verify(value string) (int64, bool)

  // auth.go
  const (
      IdleTimeout = 14 * 24 * time.Hour
      MaxAge      = 90 * 24 * time.Hour
      TouchEvery  = time.Hour
      MinPassword = 12
      MaxPassword = 72 // bytes; bcrypt's limit
  )
  type User struct{ ID int64; Name, EmailAddress string }
  func (u User) DisplayName() string // Name, or EmailAddress when Name is blank
  type Session struct{ ID, UserID int64; CreatedAt, UpdatedAt time.Time }
  func (s Session) ExpiresAt() time.Time // min(UpdatedAt+IdleTimeout, CreatedAt+MaxAge)
  type FirstUser struct{ SetupCode, Name, EmailAddress, Password string }
  type ValidationError struct{ Fields map[string][]string }
  var ErrInvalidCredentials, ErrFirstRunClosed, ErrNoSession error

  type Service struct{ /* store, secret, now func() time.Time */ }
  func NewService(s *store.Store, secret string, now func() time.Time) *Service
  func (a *Service) HasUser(ctx context.Context) (bool, error)
  func (a *Service) Authenticate(ctx context.Context, email, password string) (User, error)
  func (a *Service) CreateFirstUser(ctx context.Context, in FirstUser) (User, error)
  func (a *Service) StartSession(ctx context.Context, userID int64, ip, userAgent string) (Session, error)
  func (a *Service) ResumeSession(ctx context.Context, id int64) (Session, User, error)
  func (a *Service) EndSession(ctx context.Context, id int64) error

  // limiter.go
  type Limiter struct{ /* per key: at most Limit events in Window */ }
  func NewLimiter(limit int, window time.Duration, now func() time.Time) *Limiter
  func (l *Limiter) Allow(key string) bool
  ```

- [ ] **Step 1: Add the queries and generate.** `sqlc.yaml` uses engine `sqlite`, schema `internal/store/migrations`, queries `internal/store/queries`, output package `db` in `internal/store/db`. Every datetime column maps to `store.Time`, and every nullable one to `store.NullTime`, through `overrides`. Queries: `CountUsers`, `GetUserByEmail`, `GetUser`, `CreateUser`, `CreateSession`, `GetSession`, `TouchSession`, `DeleteSession`. Pin `sqlc` as a Go tool and run `go tool sqlc generate`. Commit the output.

- [ ] **Step 2: Write the failing key tests** in `keys_test.go`

```go
func TestSetupCodeIsStableAndTwentyHex(t *testing.T) {
    a, b := SetupCode("secret-one"), SetupCode("secret-one")
    if a != b || len(a) != 20 { t.Fatalf("got %q and %q", a, b) }
    if a == SetupCode("secret-two") { t.Fatal("same code for another secret") }
}

func TestSignerRoundTripsAndRejects(t *testing.T) {
    s := NewSigner("secret-one")
    id, ok := s.Verify(s.Sign(42))
    if !ok || id != 42 { t.Fatalf("got %d %v", id, ok) }
    for _, bad := range []string{"", "42", "42.", "42.AAAA", "x.y", "43." + strings.SplitN(s.Sign(42), ".", 2)[1],
        "eyJfcmFpbHMiOnsibWVzc2FnZSI6Ik1nPT0ifX0=--0123abcd", NewSigner("secret-two").Sign(42), strings.Repeat("9", 400) + ".AAAA"} {
        if _, ok := s.Verify(bad); ok { t.Errorf("accepted %q", bad) }
    }
}
```

- [ ] **Step 3: Implement `keys.go`** with `crypto/hkdf`, `crypto/hmac` and a constant-time compare. Run: PASS.

- [ ] **Step 4: Write the failing auth tests** in `auth_test.go`. A helper `newService(t)` opens a migrated store in `t.TempDir()` with secret `"test-secret"` and a clock the test can move. `validFirst()` returns `FirstUser{SetupCode: SetupCode("test-secret"), Name: "Ada", EmailAddress: "ada@example.com", Password: "correct horse battery"}`.

  - `TestCreateFirstUserThenCloses`: the first call returns a user; a second returns `ErrFirstRunClosed`; `HasUser` is true.
  - `TestCreateFirstUserNeedsSetupCode`: a wrong code returns `ValidationError` with `Fields["setup_code"] == ["doesn't match the one in Meridian's log"]`, and no user exists. A code in upper case with spaces around it is accepted.
  - `TestCreateFirstUserValidates`: an 11-character password gives `Fields["password"] == ["is too short (minimum is 12 characters)"]`; a 73-byte password gives `["is too long (maximum is 72 characters)"]`; `"not-an-email"` gives `Fields["email_address"] == ["is invalid"]`; `""` gives `["can't be blank"]`.
  - `TestCreateFirstUserRace`: 8 goroutines call it at once; exactly one succeeds and `CountUsers` is 1.
  - `TestAuthenticateNormalizesEmail`: `"  Ada@Example.COM "` with the right password succeeds.
  - `TestAuthenticateFailures`: wrong password, unknown address, empty fields, and a 73-byte password each return `ErrInvalidCredentials` and never another error.
  - `TestAuthenticateReadsRailsDigest`: load `store/testdata/rails.sql`, then `Authenticate(ctx, "ada@example.com", "correct horse battery")` succeeds.
  - `TestSessionIdleTimeout`: start a session, move the clock 14 days and 1 second, `ResumeSession` returns `ErrNoSession`.
  - `TestSessionMaxAge`: resume every 13 days; at 90 days and 1 second from creation it returns `ErrNoSession`.
  - `TestSessionTouchesAtMostHourly`: resume after 59 minutes leaves `updated_at`; after 61 minutes moves it to now.
  - `TestSessionTimesAreRailsText`: after `StartSession`, `SELECT typeof(created_at), length(created_at) FROM sessions` is `text`, `26`.
  - `TestEndSession`: after `EndSession`, `ResumeSession` returns `ErrNoSession`.

- [ ] **Step 5: Run them.** `go test ./internal/auth/` fails to compile.
- [ ] **Step 6: Implement `auth.go`.** Email is trimmed and lower-cased before every read and write. `Authenticate` compares against a fixed dummy digest when the user is missing, so a miss costs the same time as a wrong password. `CreateFirstUser` checks the count and inserts inside one `WriteTx`. bcrypt cost is 12, as Rails uses.
- [ ] **Step 7: Write the failing limiter test** `TestLimiterAllowsTenInThreeMinutes`: with `NewLimiter(10, 3*time.Minute, clock)`, calls 1 to 10 for `"192.0.2.1"` are allowed, call 11 is not, another key is allowed, and after 3 minutes the first key is allowed again.
- [ ] **Step 8: Implement `limiter.go`.** Keys with no recent events are dropped as others are checked, so the map can't grow without bound.
- [ ] **Step 9: Run** `go test -race ./internal/...`: PASS.
- [ ] **Step 10: Commit** `feat(server): users, sessions and first run`

### Task 4: The API and its middleware

**Files:**
- Create: `server/api/openapi.yaml`, `server/internal/api/gen.go` (generated), `server/internal/api/api.go`, `server/internal/api/middleware.go`
- Test: `server/internal/api/api_test.go`, `server/internal/api/middleware_test.go`

**Interfaces:**
- Consumes: `config.Config`, `auth.Service`, `auth.Signer`, `auth.Limiter`, `(*store.Store).Ping`.
- Produces:
  ```go
  const SessionCookie = "session_id"
  const InternalHeader = "X-Meridian-Internal"
  type Deps struct {
      Config   config.Config
      Store    *store.Store
      Auth     *auth.Service
      Signer   auth.Signer
      SignIns  *auth.Limiter   // 10 per 3 minutes, keyed by client IP
      Web      http.Handler    // everything that isn't /api or /up
      WebReady func() bool
      Log      *slog.Logger
  }
  func NewHandler(d Deps) http.Handler
  ```
  The contract, in `openapi.yaml`:

  | Method and path | Request | Answers |
  | --- | --- | --- |
  | `GET /up` | | `200` when the database answers and `WebReady()`; else `503` |
  | `GET /api/session` | cookie | `200 {"user": {"id", "name", "email_address", "display_name"}, "version"}`; `401` |
  | `POST /api/session` | `{"email_address", "password"}` | `204` with `Set-Cookie`; `401 {"error": "Try another email address or password."}`; `429 {"error": "Try again later."}` |
  | `DELETE /api/session` | cookie | `204`, cookie cleared |
  | `GET /api/first_run` | | `200 {"open": true or false}` |
  | `POST /api/first_run` | `{"setup_code", "name", "email_address", "password"}` | `201` with `Set-Cookie`; `422 {"errors": {"<field>": ["<message>"]}}`; `409` when a user exists |

  The cookie is `session_id=<Signer.Sign(id)>; Path=/; HttpOnly; SameSite=Lax; Expires=<session.CreatedAt + MaxAge>`, with `Secure` when `Config.HTTPS`. The server alone decides whether a session is still good, so the cookie is never renewed.

- [ ] **Step 1: Write `openapi.yaml`** for the table above and generate `gen.go` with `oapi-codegen` (pinned as a Go tool; `std-http-server`, `strict-server` and `models`). Commit both.

- [ ] **Step 2: Write the failing API tests** in `api_test.go`. A helper `newServer(t)` builds a handler on a migrated temporary store with `MERIDIAN_URL=http://meridian.test`, a stub `Web` that answers `200 web`, and `WebReady` true. `do(method, path, body, cookie)` sets `Host: meridian.test` and `Origin: http://meridian.test`.

  - `TestFirstRunCreatesUserAndSignsIn`: `GET /api/first_run` is `{"open":true}`; `POST` with the right code is `201` and sets `session_id` with `HttpOnly` and `SameSite=Lax`; `GET /api/session` with that cookie is `200` with `"display_name":"Ada"`; `GET /api/first_run` is now `{"open":false}`; a second `POST` is `409`.
  - `TestFirstRunWrongCode`: `422` with `{"errors":{"setup_code":["doesn't match the one in Meridian's log"]}}`.
  - `TestSignInAndOut`: `POST /api/session` with the right password is `204` with a cookie; `DELETE /api/session` is `204`; the old cookie then gets `401` from `GET /api/session`.
  - `TestSignInWrongPassword`: `401` with the error text above, and no `Set-Cookie`.
  - `TestSignInMalformedBody`: `{}` and `{"email_address": "", "password": ""}` answer `401`; `{"email_address": 5}` and a body that isn't JSON answer `400`. None answers `500`.
  - `TestSignInRateLimit`: the 11th `POST /api/session` from one address inside 3 minutes is `429` with `Retry-After: 180`.
  - `TestBadCookiesAreSignedOut`: `GET /api/session` with `session_id` set to `garbage`, to a Rails-style `abc--def`, and to a validly signed ID of a deleted session, each answer `401`.
  - `TestPasswordNeverLogged`: sign in with password `"sup3r-s3cret-passw0rd"` while `Log` writes to a buffer; the buffer doesn't contain it.
  - `TestUp`: `200`; with `WebReady` false, `503`.
  - `TestOtherPathsGoToWeb`: `GET /anything` returns the stub's `web`.

- [ ] **Step 3: Write the failing middleware tests** in `middleware_test.go`

  - `TestHostCheck`: `Host: evil.example` on `/api/session` is `403`; `Host: MERIDIAN.test` and `Host: meridian.test:80` are let through; `GET /up` with `Host: 10.0.0.5` is `200`.
  - `TestHTTPSRedirectAndHSTS`: with `MERIDIAN_URL=https://meridian.test`, a request with `X-Forwarded-Proto: http` is redirected `301` to the `https://` URL, and one with `https` carries `Strict-Transport-Security`; `/up` is never redirected. With an `http://` URL neither happens.
  - `TestChangesNeedOriginOrInternalToken`: `POST /api/session` with `Origin: http://evil.example` is `403`; with no `Origin` and no internal header, `403`; with `X-Meridian-Internal` equal to `Config.InternalToken` and no `Origin`, let through; with a wrong token, `403`. `GET` requests are never checked.
  - `TestClientIP`: the limiter key is the right-most address in `X-Forwarded-For` that is neither loopback nor private, as Rails' `remote_ip` picks it. From a loopback connection, `X-Forwarded-For: 203.0.113.9, 10.0.0.2` gives `203.0.113.9`; `198.51.100.1, 203.0.113.9` gives `203.0.113.9`, because the left one is whatever the client claimed; with no header, the connection's address.

- [ ] **Step 4: Run them.** `go test ./internal/api/` fails to compile.
- [ ] **Step 5: Implement `api.go` and `middleware.go`.** Middleware order: logging, host check, HTTPS, origin or internal token, then the mux. Tokens are compared in constant time.
- [ ] **Step 6: Run** `go test -race ./internal/...`: PASS.
- [ ] **Step 7: Commit** `feat(server): session and first-run API`

### Task 5: The Next.js app, the API client and the Content Security Policy

**Files:**
- Create: `web/` from `create-next-app`, `web/next.config.ts`, `web/proxy.ts`, `web/start.mjs`, `web/app/layout.tsx`, `web/app/styles/*.css`, `web/app/healthz/route.ts`, `web/lib/api/schema.d.ts` (generated), `web/lib/api/server.ts`, `web/lib/return-to.ts`
- Test: `web/lib/return-to.test.ts`, `web/lib/csp.test.ts`, `web/test/no-inline-style.test.ts`

**Interfaces:**
- Consumes: `server/api/openapi.yaml`; the Go server at `MERIDIAN_API_URL` (default `http://127.0.0.1:3000`); `MERIDIAN_INTERNAL_TOKEN`.
- Produces:
  ```ts
  // lib/api/server.ts (server-only)
  export async function api(): Promise<Client<paths>>
  //   openapi-fetch client: cache "no-store", sends X-Meridian-Internal, the incoming
  //   request's cookie header and X-Forwarded-For
  export async function currentUser(): Promise<User | null>   // GET /api/session; null on 401
  export async function relaySessionCookie(res: Response): Promise<void>
  //   copies the session_id cookie from an API response to the browser through cookies().set

  // lib/return-to.ts
  export function safeReturnTo(value: string | null | undefined): string  // a same-site path, else "/"

  // lib/csp.ts
  export function contentSecurityPolicy(nonce: string, dev: boolean): string
  ```
  Scripts in `package.json`: `dev`, `build`, `build:standalone` (build, then copy `.next/static` and `public` into `.next/standalone`), `lint`, `typecheck`, `test` (Vitest), `e2e` (Playwright), `generate` (`openapi-typescript ../server/api/openapi.yaml -o lib/api/schema.d.ts`).

- [ ] **Step 1: Scaffold.** `pnpm create next-app@latest web` with TypeScript, ESLint, the App Router, no Tailwind and no `src/` directory. In `next.config.ts` set `output: "standalone"` and `poweredByHeader: false`. In `tsconfig.json` keep `"strict": true` and add `"noUncheckedIndexedAccess": true`. Add `openapi-fetch`, `lucide-react`, `server-only`; dev: `openapi-typescript`, `vitest`, `@playwright/test`, `prettier`. Delete the starter page, its CSS and its images.

- [ ] **Step 2: Bring the styles over.** Copy every file in `app/assets/stylesheets/` to `web/app/styles/` unchanged, and `public/icon.svg` to `web/public/icon.svg`. `app/layout.tsx` imports `application.css` first, then the rest in alphabetical order.

- [ ] **Step 3: Write the failing unit tests**

```ts
// lib/return-to.test.ts
test.each([
  ["/apps/3", "/apps/3"], ["/servers?region=sgp", "/servers?region=sgp"],
  ["//evil.example", "/"], ["https://evil.example/x", "/"], ["/\\evil.example", "/"],
  ["javascript:alert(1)", "/"], ["apps", "/"], ["", "/"], [null, "/"], ["/session/new", "/"],
])("safeReturnTo(%j) is %j", (input, want) => expect(safeReturnTo(input)).toBe(want))
```

```ts
// lib/csp.test.ts
test("production policy has no unsafe sources", () => {
  const csp = contentSecurityPolicy("abc123", false)
  expect(csp).toContain("script-src 'self' 'nonce-abc123' 'strict-dynamic'")
  expect(csp).toContain("style-src 'self'")
  expect(csp).toContain("frame-ancestors 'none'")
  expect(csp).not.toContain("unsafe")
})
```

  `test/no-inline-style.test.ts` reads every `.tsx` file under `web/app` and `web/components` and fails on any that matches `/\bstyle=\{/`.

- [ ] **Step 4: Run** `pnpm test`: the three fail.
- [ ] **Step 5: Implement `safeReturnTo`, `contentSecurityPolicy` and `proxy.ts`.** The full policy: `default-src 'self'`, the `script-src` above, `style-src 'self'`, `img-src 'self' data:`, `font-src 'self'`, `connect-src 'self'`, `object-src 'none'`, `base-uri 'self'`, `form-action 'self'`, `frame-ancestors 'none'`. With `dev` true, `script-src` gains `'unsafe-eval'` and `style-src` gains `'unsafe-inline'`, for the dev overlay only. `proxy.ts` makes a nonce per request, passes it to rendering in the `x-nonce` request header, and sets the policy on the response. It also redirects a `GET` with no `session_id` cookie to `/session/new?return_to=<path and query>`, except for `/session/new`, `/first_run`, `/healthz` and Next.js' own assets.
- [ ] **Step 6: Implement `lib/api/server.ts`, `app/healthz/route.ts` and `start.mjs`.** Run `pnpm generate` first and commit `schema.d.ts`. `healthz` answers `200 ok`. `start.mjs`:

```js
// Runs the standalone server. The Go server holds this process's stdin and
// closes it to stop us; it can't signal a process that runs as another user.
process.stdin.on("end", () => process.exit(0))
process.stdin.on("error", () => process.exit(0))
process.stdin.resume()
await import("./server.js")
```

- [ ] **Step 7: Run** `pnpm test && pnpm typecheck && pnpm lint && pnpm build`: all pass.
- [ ] **Step 8: Commit** `feat(web): Next.js app with the API client and CSP`

### Task 6: Sign-in and first-run pages

**Files:**
- Create: `web/app/(auth)/layout.tsx`, `web/app/(auth)/session/new/page.tsx`, `web/app/(auth)/first_run/page.tsx`, `web/app/(auth)/actions.ts`, `web/components/icon.tsx`
- Test: `web/e2e/auth.spec.ts`, `web/e2e/serve.sh`, `web/playwright.config.ts`

**Interfaces:**
- Consumes: `api()`, `relaySessionCookie`, `safeReturnTo` from Task 5; the API from Task 4.
- Produces:
  ```ts
  // app/(auth)/actions.ts ("use server")
  type FormState = { error?: string; errors?: Record<string, string[]>; values?: Record<string, string> }
  export async function signIn(prev: FormState, form: FormData): Promise<FormState>    // redirects to safeReturnTo(return_to)
  export async function firstRun(prev: FormState, form: FormData): Promise<FormState>  // redirects to "/"

  // components/icon.tsx
  export function Icon(props: { name: IconName; className?: string; size?: number }): JSX.Element
  //   ICONS maps a meaning to a lucide-react icon, as IconsHelper::ICONS does. Copy its
  //   names and choices, without `jobs`. "logo" is Meridian's own mark: the LOGO shapes in
  //   app/helpers/icons_helper.rb, as an inline SVG component.
  ```
  `e2e/serve.sh` builds the Go binary and the standalone web app, then runs `meridian` with a fresh `MERIDIAN_DATA_DIR`, `SECRET_KEY_BASE=e2e-secret`, `MERIDIAN_URL=http://127.0.0.1:3100`, `PORT=3100` and `MERIDIAN_WEB_DIR=web/.next/standalone`. It depends on Task 8's supervisor, so this task's e2e spec is written here and first run green in Task 8.

- [ ] **Step 1: Build the pages** from `app/views/layouts/auth.html.erb`, `app/views/sessions/new.html.erb` and `app/views/first_runs/show.html.erb`: the same elements, class names, labels, `autocomplete`, `maxlength` and `minlength` values. Both forms use `useActionState`, so they work without JavaScript. Differences from Rails:
  - `/session/new` redirects to `/first_run` when `GET /api/first_run` says `open`; `/first_run` redirects to `/` when it doesn't.
  - The setup code hint reads: `Proves you have access to the server. Find it in Meridian's log (kamal app logs | grep "setup code"), or run meridian setup-code on the server.`
  - Field errors show as `<Label> <message>`, for example `Password is too short (minimum is 12 characters)`.
  - A failed sign-in keeps the email address in the field and shows the API's `error` text in the alert that `shared/_flash.html.erb` renders today.
  - After first run the person lands on `/`. Phase 2 changes this to `/projects`.

- [ ] **Step 2: Write the e2e spec** `e2e/auth.spec.ts`. The setup code for `e2e-secret` comes from running `meridian setup-code` in `serve.sh` and exporting it as `E2E_SETUP_CODE`.

  - `first run needs the setup code`: `/` lands on `/first_run`; submitting code `wrong` shows `Setup code doesn't match the one in Meridian's log` and stays.
  - `first run creates the one user, then closes`: with the right code, `ada@example.com` and `correct horse battery`, the page lands on `/`; visiting `/first_run` again lands on `/`.
  - `a wrong password starts no session`: shows `Try another email address or password.` and the email field still holds the address.
  - `signing in goes back to the page that asked`: signed out, `/settings` lands on `/session/new?return_to=%2Fsettings`; after signing in the URL is `/settings`.
  - `sign-in refuses to leave the site`: `/session/new?return_to=//evil.example`, sign in, the URL's host is still `127.0.0.1:3100` and its path is `/`.
  - `no page breaks the Content Security Policy`: collect `console` errors and `securitypolicyviolation` events on `/session/new` and `/first_run`; both lists are empty, and the response carries a `content-security-policy` header with a nonce.

- [ ] **Step 3: Run** `pnpm test && pnpm typecheck && pnpm lint`: PASS. The e2e spec runs in Task 8.
- [ ] **Step 4: Commit** `feat(web): sign-in and first-run pages`

### Task 7: The shell

**Files:**
- Create: `web/app/(shell)/layout.tsx`, `web/app/(shell)/page.tsx`, `web/app/(shell)/[...rest]/page.tsx`, `web/app/(shell)/actions.ts`, `web/components/sidebar.tsx`, `web/components/topbar.tsx`, `web/components/theme-switch.tsx`, `web/components/tooltips.tsx`
- Modify: `web/app/layout.tsx` (theme attribute from the cookie)
- Test: `web/e2e/shell.spec.ts`, `web/components/sidebar.test.ts`

**Interfaces:**
- Consumes: `currentUser()`, `api()`, `Icon`.
- Produces:
  ```ts
  // app/(shell)/actions.ts ("use server")
  export async function signOut(): Promise<void>   // DELETE /api/session, clear the cookie, redirect to /session/new

  // components/sidebar.tsx
  export const PLACES: { label: string; href: string; icon: IconName; group: "main" | "manage" | "system" }[]
  export function isCurrent(href: string, pathname: string): boolean
  ```
  `PLACES`, in order. Main: Board `/`, Map `/map`, Apps `/apps`, Servers `/servers`, Traffic `/traffic`, Activity `/events`. Manage: Projects `/projects`, Agents `/agents`, Tunnels `/tunnels`, Secrets `/secrets`. System: Settings `/settings`. There is no Jobs link.

- [ ] **Step 1: Write the failing unit test** `components/sidebar.test.ts`: `isCurrent("/", "/")` and `isCurrent("/", "/board")` are true; `isCurrent("/", "/apps")` is false; `isCurrent("/apps", "/apps/3")` is true; `isCurrent("/apps", "/approvals")` is false; `PLACES.map(p => p.label)` equals the list above.

- [ ] **Step 2: Build the shell** from `app/views/layouts/application.html.erb`, `_sidebar.html.erb` and `_topbar.html.erb`, with the same elements, class names, `aria` attributes and `popover` use.
  - `app/layout.tsx` reads the `theme` cookie and sets `data-theme` on `<html>` only for `light` or `dark`.
  - `(shell)/layout.tsx` calls `currentUser()` and redirects to `/session/new` on `null`. It reads the `sidebar` cookie and renders `data-collapsed` when it is `collapsed`.
  - `sidebar.tsx` is a client component for the toggle: it flips `data-collapsed`, writes `sidebar=collapsed` or `sidebar=expanded` for a year with `SameSite=Lax`, and updates the button's label, `aria-expanded` and tooltip, as `sidebar_controller.js` does.
  - `theme-switch.tsx` ports `theme_controller.js`: three buttons with `aria-pressed`; System deletes the cookie and the attribute.
  - `topbar.tsx` has the menu button, the account menu (avatar, display name, email address, theme switch, a Sign out form bound to `signOut`, and `Meridian <version>`). It has no search box; search arrives in phase 3.
  - `tooltips.tsx` ports `tooltip_controller.js` as one client component mounted in the root layout.
  - `(shell)/page.tsx` and `[...rest]/page.tsx` render the page header with the place's name and an empty state that says `This page arrives in a later phase of the rewrite.`

- [ ] **Step 3: Write the e2e spec** `e2e/shell.spec.ts`, signed in:
  - `the sidebar names its places and offers to collapse`: the eleven labels are links in order, and the Board link has `aria-current="page"` on `/`.
  - `a collapsed sidebar is rendered collapsed, with no flicker`: click the toggle, reload with JavaScript disabled, `.shell` has `data-collapsed` in the HTML.
  - `the theme is rendered from the cookie`: pick Dark, reload with JavaScript disabled, `<html data-theme="dark">`; pick System, reload, the attribute is absent.
  - `signing out ends the session`: Sign out lands on `/session/new`, and `/` then redirects there again.
  - `the shell breaks no Content Security Policy`: no violations on `/`.

- [ ] **Step 4: Run** `pnpm test && pnpm typecheck && pnpm lint`: PASS.
- [ ] **Step 5: Commit** `feat(web): the shell with sidebar, top bar and theme`

### Task 8: One process tree

**Files:**
- Create: `server/internal/web/supervisor.go`, `server/internal/web/proxy.go`, `server/cmd/meridian/main.go`, `bin/dev-next`
- Test: `server/internal/web/supervisor_test.go`, `server/internal/web/proxy_test.go`, `server/cmd/meridian/main_test.go`

**Interfaces:**
- Consumes: everything above.
- Produces:
  ```go
  // package web
  const Addr = "127.0.0.1:3001"
  type Supervisor struct {
      Command []string       // argv of the child
      Env     []string       // its whole environment
      Dir     string
      Probe   string         // URL polled every 250 ms until it answers 200
      Log     *slog.Logger
  }
  func (s *Supervisor) Run(ctx context.Context) error // starts, restarts with backoff 1 s doubling to 30 s, stops on ctx
  func (s *Supervisor) Ready() bool
  func Command(cfg config.Config) (argv, env []string)
  func Proxy(target *url.URL, ready func() bool) http.Handler
  ```
  The proxy doesn't compress. It passes `Accept-Encoding` through, and Next.js compresses its own responses.
  `Command` returns nil `argv` when `cfg.WebDir` is empty (development: something else runs Next.js on `Addr`, and `Ready` reports what the probe says). The child's environment is exactly: `NODE_ENV=production`, `PORT=3001`, `HOSTNAME=127.0.0.1`, `MERIDIAN_API_URL=http://127.0.0.1:<cfg.Port>`, `MERIDIAN_INTERNAL_TOKEN`, `MERIDIAN_VERSION`, `PATH=/usr/local/bin:/usr/bin:/bin`. With `cfg.WebUser` set, `argv` is `/usr/bin/sudo --non-interactive --user=<WebUser> /usr/bin/env --ignore-environment <KEY=value…> node start.mjs`, the form `KamalConfig.command` uses for the parser; otherwise `node start.mjs`.

  The supervisor stops the child by closing its stdin and waiting up to 10 seconds. It never relies on a signal reaching the child, because a child run through `sudo` belongs to another user.

  `meridian` with no arguments serves. `meridian setup-code` prints `auth.SetupCode` and exits `0`. On boot the server sets the data directory to mode `0700`, runs `store.Migrate`, and logs `Meridian setup code: <code>` while no user exists.

- [ ] **Step 1: Write the failing supervisor tests.** They use a tiny test child built from `testdata/child/main.go`, which serves `200` on a port from its environment and exits when stdin closes.
  - `TestSupervisorBecomesReady`: `Ready()` turns true within 5 seconds.
  - `TestSupervisorRestartsADeadChild`: kill the child's process; `Ready()` turns false, then true again within 5 seconds.
  - `TestSupervisorStopsChildByClosingStdin`: cancel the context; `Run` returns within 10 seconds and the child's PID is gone.
  - `TestCommandEnvironmentIsExact`: `Command` with `WebUser` empty returns only the seven variables above, and nothing from the parent's environment. In particular no entry starts with `SECRET_KEY_BASE` or `GITHUB_`.
  - `TestCommandUsesSudoForWebUser`: with `WebUser: "meridian-web"`, `argv[:5]` is `/usr/bin/sudo --non-interactive --user=meridian-web /usr/bin/env --ignore-environment`.

- [ ] **Step 2: Write the failing proxy tests**
  - `TestProxyForwards`: a request reaches a stub upstream with its path, query, cookie and `X-Forwarded-For`.
  - `TestProxyAnswers502WhenNotReady`: with `ready` false, the answer is `502`, `Content-Type: text/plain`, body `Meridian is starting. Try again in a moment.`, and `Retry-After: 2`.
  - `TestProxyAnswers502WhenUpstreamRefuses`: the same answer when the upstream port is closed.

- [ ] **Step 3: Write the failing main test** `TestSetupCodeSubcommand`: running `run([]string{"setup-code"}, getenv, stdout)` with `SECRET_KEY_BASE=test-secret` prints `auth.SetupCode("test-secret")` and a newline, and returns `0`.

- [ ] **Step 4: Run them.** `go test ./internal/web/ ./cmd/...` fails to compile.
- [ ] **Step 5: Implement the supervisor, the proxy and `main.go`.** `main` shuts down on `SIGTERM` and `SIGINT`: stop accepting, let requests finish for up to 10 seconds, stop the child, close the store.
- [ ] **Step 6: Write `bin/dev-next`.** It exports `MERIDIAN_URL=http://localhost:3000`, a fixed development `SECRET_KEY_BASE` and `MERIDIAN_INTERNAL_TOKEN`, `MERIDIAN_DATA_DIR=storage/next`, then runs `go run ./cmd/meridian` in `server/` and `pnpm dev --port 3001 --hostname 127.0.0.1` in `web/`, and stops both on exit.
- [ ] **Step 7: Run everything.** `cd server && go test -race ./...`: PASS. `cd web && pnpm e2e`: the specs from Tasks 6 and 7 pass against `e2e/serve.sh`.
- [ ] **Step 8: Add the fifth Review Focus test** to `e2e/shell.spec.ts`, `the server says so while the web app is down`: the test runs `pkill -f start.mjs`, then `GET /up` is `503` and `GET /` is `502` with the plain message, `GET /api/first_run` is still `200`, and within 10 seconds `/` renders again.
- [ ] **Step 9: Commit** `feat(server): run and supervise the Next.js server`

### Task 9: The image and CI

**Files:**
- Create: `Dockerfile.next`, `Dockerfile.next.dockerignore`
- Modify: `config/ci.rb`, `.github/workflows/ci.yml`
- Test: `script/smoke-next.sh`

**Interfaces:**
- Consumes: the `meridian` binary, `web/.next/standalone` from `pnpm build:standalone`.
- Produces: an image whose `docker run` line is the README's, with the tag changed.

- [ ] **Step 1: Write `script/smoke-next.sh`**, which fails on the first error:

```bash
#!/usr/bin/env bash
set -euo pipefail
docker build -f Dockerfile.next -t meridian-next .
docker rm -f meridian-next-smoke 2>/dev/null || true
docker run -d --name meridian-next-smoke -p 127.0.0.1:3900:80 -v meridian-next-smoke:/rails/storage \
  -e SECRET_KEY_BASE=smoke-secret -e MERIDIAN_URL=http://localhost:3900 meridian-next
trap 'docker rm -f meridian-next-smoke; docker volume rm meridian-next-smoke' EXIT
for i in $(seq 1 60); do curl -fsS http://localhost:3900/up >/dev/null 2>&1 && break; sleep 1; done
curl -fsS http://localhost:3900/up
test "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:3900/first_run)" = 200
docker logs meridian-next-smoke 2>&1 | grep -q "Meridian setup code: "
test "$(docker exec meridian-next-smoke stat -c %a /rails/storage)" = 700
# The web server runs as its own user and cannot read the database or Meridian's environment.
docker exec meridian-next-smoke sh -c 'ps -o user= -C node | grep -qx meridian-web'
! docker exec -u meridian-web meridian-next-smoke cat /rails/storage/production.sqlite3 >/dev/null 2>&1
! docker exec -u meridian-web meridian-next-smoke cat /proc/1/environ >/dev/null 2>&1
```

- [ ] **Step 2: Run it.** It fails: no `Dockerfile.next`.
- [ ] **Step 3: Write `Dockerfile.next`.**
  - Stage `server`: `golang:1.27`, `CGO_ENABLED=0 go build -trimpath -o /out/meridian ./cmd/meridian` in `server/`.
  - Stage `web`: `node:24-slim` with `corepack enable`, `pnpm install --frozen-lockfile`, `pnpm build:standalone` in `web/`.
  - Final stage: `node:24-slim` plus `sudo` and `procps`.
    - That image already has a `node` user with UID 1000: remove it, then create `rails` with UID and GID 1000, `meridian-parse` (1001) and `meridian-web` (1002), the last two as system users with no home and no shell.
    - `/etc/sudoers.d/meridian` holds `Defaults:rails !use_pty, !lecture`, the existing `meridian-parse` line, and `rails ALL=(meridian-web) NOPASSWD: /usr/bin/env`. Run `visudo --check`.
    - Copy the binary to `/rails/bin/meridian` and the standalone output with `start.mjs` to `/rails/web`, readable by `meridian-web` and owned by root.
    - `ENV PORT=80 MERIDIAN_DATA_DIR=/rails/storage MERIDIAN_WEB_DIR=/rails/web MERIDIAN_WEB_USER=meridian-web MERIDIAN_PARSE_USER=meridian-parse`, with `ARG VERSION=dev` and `ENV MERIDIAN_VERSION=$VERSION`.
    - `LABEL service="meridian"`, `USER 1000:1000`, `WORKDIR /rails`, `EXPOSE 80`, `CMD ["/rails/bin/meridian"]`.
  - Ruby and `kamal-parse` join the image in phase 2.
- [ ] **Step 4: Run** `script/smoke-next.sh`: every line passes.
- [ ] **Step 5: Add the checks to `config/ci.rb`**, after the agent's steps:

```ruby
  step "Server: vet", "cd server && go vet ./..."
  step "Server: staticcheck", "cd server && $(go env GOPATH)/bin/staticcheck ./..."
  step "Server: generated code is current", "cd server && go generate ./... && git diff --exit-code -- ."
  step "Server: test", "cd server && go test -race ./..."
  step "Web: install", "cd web && pnpm install --frozen-lockfile"
  step "Web: generated types are current", "cd web && pnpm generate && git diff --exit-code -- lib/api"
  step "Web: lint", "cd web && pnpm lint"
  step "Web: types", "cd web && pnpm typecheck"
  step "Web: test", "cd web && pnpm test"
  step "Web: end to end", "cd web && pnpm exec playwright install --with-deps chromium && pnpm e2e"
```

  Add `server/generate.go` with one `//go:generate` line each for `go tool sqlc generate` and the `oapi-codegen` run, so the generated-code step has something to run. In `.github/workflows/ci.yml`, set up Node 24 and pnpm in the job that runs `bin/ci`, and add a job that runs `script/smoke-next.sh`.
- [ ] **Step 6: Run** `bin/ci`: every step is green, the Rails ones included.
- [ ] **Step 7: Commit** `build: the Go and Next.js image, and its checks in CI`

## Done when

- `bin/ci` and `script/smoke-next.sh` pass on `go-nextjs`.
- With `bin/dev-next`, a new database goes from `/` to first run to the shell, and sign-out and sign-in work.
- `MERIDIAN_DATA_DIR` pointed at a copy of a Rails-written database: the server boots, and the Rails-created user signs in with their existing password.
- `git diff main -- agent app db lib test Gemfile Dockerfile` is empty.

## Carried into phase 2

Phase 1 is built on `go-nextjs` and passed a whole-branch review. These came out of that review and were held for the phase 2 plan. The first three open that plan, before any data endpoint or the parser.

1. **Deny-by-default API authentication.** One middleware with an allowlist (`/up`, session, first run) that puts the user in the request context, so a handler that forgets to check fails closed. The internal token never counts as authentication.
2. **A process model for the parser.** Go is PID 1, reaps nothing it didn't start and can't signal another user's processes. Untrusted Ruby that double-forks would outlive its 60-second limit. Decide on an init for reaping and a kill-by-user for survivors, and add smoke checks that `meridian-parse` can't read the database or `/proc/1/environ` and can't write under `/rails`.
3. **`govulncheck` in CI,** pinned as `staticcheck` is.
4. A flash or notice mechanism across redirects.
5. A tools-only `go.mod`, so the shipped module graph doesn't carry `sqlc`'s and `oapi-codegen`'s dependencies.
6. A connection cap on the read pool; re-probing the Next.js server's readiness; a response-header timeout on the proxy.
7. Request IDs in logs, and no log line for `/up`.
8. A dependency audit for `web/`.
9. On a LAN install the sign-in rate-limit key comes from a client-supplied `X-Forwarded-For`, as it does in Rails. Decide whether that is acceptable.
10. `web/proxy.ts` builds its sign-in redirect from `request.url`, which the rule in `web/AGENTS.md` forbids elsewhere. It works there because Next.js relativises redirects made in the proxy file. Add a comment naming the exception.
11. The `(shell)/[...rest]` placeholder answers every unknown path with `200`. It must be gone by cutover.
12. `.github/workflows/ci.yml` has never run with the new jobs. Push the branch and watch it.
