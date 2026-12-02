# Platform phase 1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A project in `nodes` mode deploys with no CI and no SSH: `kaji node` on each server polls Meridian for the units Git places there, runs them with Kaji's own per-host deploy, and reports back.

**Architecture:** Git stays the record. Meridian's sync already knows which app runs on which server at which version. It now also keeps each app's config text and, for `nodes` projects, encrypted secret values, and serves one server's units at `GET /agent/desired`. `kaji node` reconciles them through the local Docker socket with the same code `kaji deploy` uses over SSH, and posts results to `POST /agent/reports`, which drive deploy status.

**Tech Stack:** Go (kaji, server), SQLite via sqlc, oapi-codegen, Next.js (web), Docker-in-Docker lab.

**Spec:** `contributing/specs/2026-12-02-platform-phase-1-design.md`

## Global Constraints

- `ci` projects behave exactly as today. Every server change is gated on `deploy_mode = 'nodes'`.
- Kaji and the agent keep the Go standard library plus what `kaji/go.mod` already has. No new dependencies in `kaji/` or `agent/`.
- The meridian-agent is not changed.
- Secret values are never logged, never returned by the API, never in an event's details, and never in a report's `error`.
- `GET /agent/desired` answers only a per-server token that a snapshot has bound to a server (`agent_tokens.server_id` set, `fleet = false`, not revoked). Anything else gets `403`.
- `POST /agent/reports` bodies are at most 256 KiB, and a report `error` at most 4 KiB (truncated by the node).
- A node removes app containers only for keys in `Desired.Remove`. It never removes accessories.
- Container names, the labels `service`/`role`/`destination` and Torii's request log shape stay as the agent reads them.
- One migration file per change set: `server/internal/store/migrations/0002_nodes.sql`.
- Checks: `bin/ci` passes at the end of every task that touches code.

## Review Focus

1. **Meridian unreachable or answering 5xx:** the node keeps every container running and removes nothing. Test: `TestPassFetchErrorChangesNothing` (Task 4).
2. **A project switched back to `ci`, or deleted from Meridian:** its units leave `units` but never appear in `remove`, so the node leaves them running. Tests: `TestRemoveSkipsCIProject`, `TestRemoveSkipsDeletedProject` (Task 9).
3. **A secret value rotated with no new version:** the next pass replaces the app container with one that has the new env. Tests: `TestPlanSpecHashChangedReplaces` (Task 1), `TestPassSecretRotationRedeploys` (Task 4).
4. **A fleet token, an unbound token or a revoked token asking for desired state:** `403`, with no secret in the body. Test: `TestDesiredRefusesFleetAndUnboundTokens` (Task 10).
5. **The node crashes mid-deploy and leaves its lock:** on start it releases locks held by `kaji-node@<hostname>` and the next pass succeeds. A lock held by someone else still fails the unit. Test: `TestStartReleasesOwnLocks` (Task 4).

---

### Task 1: App containers carry a spec hash; a changed spec replaces them

**Files:**
- Modify: `kaji/internal/deploy/names.go`, `kaji/internal/deploy/plan.go`, `kaji/internal/deploy/run.go` (`spec`, `host`)
- Test: `kaji/internal/deploy/plan_test.go`, `kaji/internal/deploy/run_test.go`

**Interfaces:**
- Produces: `const SpecHashLabel = "meridian.spec.hash"`; `func specHash(s docker.ContainerSpec) string` (sha256 hex of the spec's JSON with `Labels` emptied, the same way `accessorySpec` hashes in `accessory.go`); `Plan(cfg *appconfig.Config, host, version, imageID string, hashes map[string]string, existing []docker.Container) []RolePlan`, where `hashes` is role name → spec hash.

- [ ] **Step 1: Write the failing tests**

```go
func TestPlanSpecHashChangedReplaces(t *testing.T) {
	c := ctr("shop", "web", "", "v1", "running", "img1", 1)
	c.Labels[SpecHashLabel] = "old"
	p := Plan(cfg(), "h1", "v1", "img1", map[string]string{"web": "new"}, []docker.Container{c})
	// want: p[0].Keep == false, p[0].Rename != nil && p[0].Rename.ID == c.ID
}
func TestPlanSpecHashSameKeeps(t *testing.T)            // label "same", hashes "same" -> Keep
func TestPlanMissingSpecHashKeeps(t *testing.T)         // no label (made before this change) -> Keep, so a Kaji upgrade restarts nothing
func TestRunLabelsSpecHash(t *testing.T)                // created container's Labels[SpecHashLabel] == specHash(its spec without labels)
func TestRunRotatedSecretReplaces(t *testing.T)         // deploy v1 with SECRET=a, again v1 with SECRET=b: second run creates a new container
```

- [ ] **Step 2: Run them and check they fail**

Run: `cd kaji && go test ./internal/deploy/ -run 'SpecHash|RotatedSecret' -v`
Expected: FAIL (compile error: `SpecHashLabel` undefined, `Plan` arity).

- [ ] **Step 3: Implement**

In `runner.spec`, compute the hash over the spec before labels are attached, then set `labels[SpecHashLabel]`. In `runner.host`, build `hashes` from `r.spec(ref, role)` for each role on the host and pass it to `Plan`. In `planRole`, `Keep` also needs `c.Labels[SpecHashLabel] == "" || c.Labels[SpecHashLabel] == hashes[role.Name]`. Update the existing `Plan` callers in tests to pass `nil`.

- [ ] **Step 4: Run all Kaji tests**

Run: `cd kaji && go test -race ./...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add kaji/internal/deploy
git commit -m "feat(kaji): a changed env or spec replaces an app container"
```

---

### Task 2: Per-host deploy and removal as functions

**Files:**
- Modify: `kaji/internal/deploy/run.go`
- Create: `kaji/internal/deploy/remove.go`
- Test: `kaji/internal/deploy/run_test.go`, `kaji/internal/deploy/remove_test.go`

**Interfaces:**
- Consumes: Task 1's `Plan`.
- Produces:
  - `func RunHost(ctx context.Context, cfg *appconfig.Config, host string, d Docker, o Options) error`: the per-host flow `runner.host` runs today, with secrets read through `o.Getenv` and `o.Connect` not needed. `Run` calls it through `eachHost`.
  - `func RemoveHost(ctx context.Context, d Docker, app, destination string, o Options) error`: takes the app's lock; for each container labelled `service=app` with a `role` label and `destination=destination`, runs `torii remove <Service(app, role, destination)>` once per role (ignoring "not found"), then stops and removes the container; releases the lock.

- [ ] **Step 1: Write the failing tests**

```go
func TestRunHostDeploysOneHost(t *testing.T)        // fake docker for "h1": same calls TestRunHappyPath expects for h1; nothing for h2
func TestRunHostMissingSecretNamesIt(t *testing.T)  // Getenv returns "" for SECRET_KEY_BASE -> error contains "SECRET_KEY_BASE"
func TestRemoveHostRemovesAppNotAccessories(t *testing.T) // web v1 running, web v0 stopped, accessory shop-db running
                                                    // -> exec ["torii","remove","shop-web"], stop+remove both web, shop-db untouched
func TestRemoveHostOtherDestinationUntouched(t *testing.T)
func TestRemoveHostLockHeld(t *testing.T)           // lock container exists with another holder -> error names holder, nothing removed
```

- [ ] **Step 2: Run them and check they fail**

Run: `cd kaji && go test ./internal/deploy/ -run 'RunHost|RemoveHost' -v`
Expected: FAIL (undefined: `RunHost`, `RemoveHost`).

- [ ] **Step 3: Implement** `RunHost` by moving the body of `runner.host`, and `RemoveHost` with `takeLock` and the `torii remove` exec form that `switchTorii` already uses.

- [ ] **Step 4: Run all Kaji tests**

Run: `cd kaji && go test -race ./...`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add kaji/internal/deploy
git commit -m "feat(kaji): deploy or remove an app on one host"
```

---

### Task 3: The node contract package

**Files:**
- Create: `kaji/nodeapi/nodeapi.go`
- Test: `kaji/nodeapi/nodeapi_test.go`

**Interfaces:**
- Produces: `Desired`, `Unit`, `Report`, `UnitReport`, `Key`, `Fingerprint`, `Revision`, exactly as in the spec's "Contract" section; the status constants `StatusApplying = "applying"`, `StatusSucceeded = "succeeded"`, `StatusFailed = "failed"`, `StatusRemoved = "removed"`; and `const MaxErrorBytes = 4 << 10`.

- [ ] **Step 1: Write the failing tests**

```go
func TestKey(t *testing.T)                       // Key("shop","") == "shop"; Key("shop","production") == "shop-production"
func TestFingerprintIgnoresItsOwnField(t *testing.T) // Fingerprint(u) equal with u.Fingerprint "" and "x"
func TestFingerprintSeesSecretsAndRedeploys(t *testing.T) // changing Secrets["A"] or Redeploys changes it
func TestFingerprintMapOrderStable(t *testing.T) // Files/Secrets built in different insertion orders -> same fingerprint
func TestRevisionOrderIndependent(t *testing.T)  // units [a,b] and [b,a], remove [x,y] and [y,x] -> same revision
```

- [ ] **Step 2: Run them and check they fail**

Run: `cd kaji && go test ./nodeapi/ -v`
Expected: FAIL (package doesn't exist).

- [ ] **Step 3: Implement** with `encoding/json` (map keys are already sorted on output) and `crypto/sha256`.

- [ ] **Step 4: Run them and check they pass**

Run: `cd kaji && go test ./nodeapi/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add kaji/nodeapi
git commit -m "feat(kaji): nodeapi, the contract between Meridian and kaji node"
```

---

### Task 4: The reconciler

**Files:**
- Create: `kaji/internal/node/node.go`, `kaji/internal/node/state.go`
- Test: `kaji/internal/node/node_test.go` (a fake `deploy.Docker`; reuse the shape of `deploy/fake_test.go` by copying what it needs, since test files can't be imported)

**Interfaces:**
- Consumes: `deploy.RunHost`, `deploy.RemoveHost`, `deploy.AccessoryUp`, `deploy.ReleaseLock`, `appconfig.Load`, `nodeapi.*`.
- Produces:

```go
type Source interface {
	Desired(ctx context.Context, etag string) (d nodeapi.Desired, changed bool, err error)
	Report(ctx context.Context, r nodeapi.Report) error
}

type Node struct {
	Source     Source
	Docker     deploy.Docker
	Hostname   string        // holder is "kaji-node@" + Hostname
	ToriiImage string
	StatePath  string        // /var/lib/kaji-node/state.json
	RetryAfter time.Duration // failed units; zero means 60s
	Now        func() time.Time
	Out        io.Writer
}

func (n *Node) Start(ctx context.Context) error // loads state, releases own locks for every key in state
func (n *Node) Pass(ctx context.Context) error   // one fetch-apply-remove-report pass
func (n *Node) Run(ctx context.Context, every time.Duration) error // Start, then Pass every `every` until ctx ends

// state.json
type state struct {
	ETag  string                `json:"etag"`
	Units map[string]unitState `json:"units"` // by key
}
type unitState struct {
	Project     int64     `json:"project"`
	App         string    `json:"app"`
	Destination string    `json:"destination"`
	Fingerprint string    `json:"fingerprint"`
	Status      string    `json:"status"`
	FailedAt    time.Time `json:"failed_at,omitzero"`
}
```

`AccessoryUp` and `RunHost` need `deploy.Options` with `Connect` returning `n.Docker` (with a no-op close), `Getenv` reading `u.Secrets`, `Holder`, `ToriiImage` and `Out`. `AccessoryUp` should run only for accessories whose hosts include `u.Host`. If `AccessoryUp` today runs every host, filter by building a `cfg` copy whose accessory hosts are `[u.Host]`.

- [ ] **Step 1: Write the failing tests**

```go
func TestPassAppliesNewUnit(t *testing.T)            // desired 1 unit v1 -> RunHost calls seen; reports [applying, succeeded]; state fingerprint saved
func TestPassSkipsUnchangedFingerprint(t *testing.T) // second pass, same desired (304) -> no docker calls, no reports
func TestPassFetchErrorChangesNothing(t *testing.T)  // Source.Desired errors -> no docker calls, nil error from Pass is not required but state unchanged
func TestPassEmptyVersionOnlyAccessories(t *testing.T) // Version "" -> AccessoryUp only, no app pull
func TestPassFailureReportsAndRetries(t *testing.T)  // RunHost fails -> report failed with error; next pass before RetryAfter: no retry; after: retry
func TestPassErrorTruncatedTo4KiB(t *testing.T)
func TestPassSecretRotationRedeploys(t *testing.T)   // same version, Secrets changed -> new container created (Task 1 hash)
func TestPassRemovesOnlyListedKnownKeys(t *testing.T) // remove ["shop","ghost"]: shop in state -> RemoveHost + report removed + forgotten; ghost ignored
func TestPassNeverRemovesUnlisted(t *testing.T)      // unit vanishes from units, not in remove -> nothing removed, state keeps it
func TestStartReleasesOwnLocks(t *testing.T)         // lock with holder kaji-node@n1 -> released; lock with holder ci@x -> kept, unit fails naming ci@x
func TestStateSurvivesRestart(t *testing.T)          // new Node on same StatePath sends stored ETag
```

- [ ] **Step 2: Run them and check they fail**

Run: `cd kaji && go test ./internal/node/ -v`
Expected: FAIL (package doesn't exist).

- [ ] **Step 3: Implement.** Units apply one at a time in key order. Write `state.json` atomically (temp file + rename) after each unit. Store the response's ETag only after every unit in it is applied or failed, so a crash mid-pass refetches.

- [ ] **Step 4: Run them and check they pass**

Run: `cd kaji && go test -race ./internal/node/ -v`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add kaji/internal/node
git commit -m "feat(kaji): node reconciler applies Meridian's units on its own host"
```

---

### Task 5: `kaji node`: HTTP source, command, image

**Files:**
- Create: `kaji/internal/node/http.go`, `kaji/Dockerfile`
- Modify: `kaji/cmd/kaji/main.go` (usage text and dispatch), `.github/workflows/*` release job that builds images (add `ghcr.io/bigint/meridian-kaji`, the same way the Torii image is built)
- Test: `kaji/internal/node/http_test.go`, `kaji/cmd/kaji/main_test.go`

**Interfaces:**
- Produces: `func NewHTTPSource(baseURL, token string, client *http.Client) Source`. `Desired` sends `If-None-Match: <etag>` and treats `304` as `changed=false`. `Report` posts JSON. Both send `Authorization: Bearer <token>` and `User-Agent: kaji-node/<version>`, and refuse a response body over 8 MiB. A non-2xx is an error naming the status, never the body.
- Command: `kaji node [--interval 5s]`, env `MERIDIAN_URL`, `MERIDIAN_TOKEN` (both required, exit 2 if missing), `KAJI_TORII_IMAGE` (default as `kaji deploy`), `DOCKER_HOST` (default `unix:///var/run/docker.sock`), `KAJI_NODE_STATE` (default `/var/lib/kaji-node/state.json`). The hostname comes from `/host/etc/hostname` if mounted, else `os.Hostname()`.
- Image: `ghcr.io/bigint/meridian-kaji:<version>`, static binary on `gcr.io/distroless/static`, entrypoint `kaji`, default command `node`.

- [ ] **Step 1: Write the failing tests**

```go
func TestHTTPSourceSendsETagAnd304(t *testing.T)  // httptest server asserts If-None-Match, returns 304 -> changed=false
func TestHTTPSource403IsError(t *testing.T)       // error mentions 403 and not the body text
func TestHTTPSourceBodyLimit(t *testing.T)        // 9 MiB body -> error
func TestReportPostsJSON(t *testing.T)
func TestNodeCommandNeedsURLAndToken(t *testing.T) // run([]string{"node"}, ...) with empty env -> exit 2, stderr names MERIDIAN_URL
```

- [ ] **Step 2: Run them and check they fail**

Run: `cd kaji && go test ./internal/node/ ./cmd/kaji/ -run 'HTTPSource|Report|NodeCommand' -v`
Expected: FAIL

- [ ] **Step 3: Implement.** The local Docker comes from `docker.New` with a dial to the unix socket path (or TCP for `tcp://`).

- [ ] **Step 4: Run the tests, then build the image**

Run: `cd kaji && go test -race ./... && docker build -t meridian-kaji:dev .`
Expected: PASS, then the image builds.

- [ ] **Step 5: Commit**

```bash
git add kaji .github/workflows
git commit -m "feat(kaji): kaji node polls Meridian and reconciles; meridian-kaji image"
```

---

### Task 6: Schema for nodes

**Files:**
- Create: `server/internal/store/migrations/0002_nodes.sql`, `server/internal/store/queries/secret_values.sql`, `server/internal/store/queries/unit_reports.sql`
- Modify: `server/internal/store/queries/projects.sql`, `server/internal/store/queries/apps.sql`; regenerate `server/internal/store/db`
- Test: `server/internal/store/migrate_test.go`

**Interfaces:**
- Produces (SQL):

```sql
ALTER TABLE projects ADD COLUMN deploy_mode varchar DEFAULT 'ci' NOT NULL;      -- 'ci' | 'nodes'
ALTER TABLE apps ADD COLUMN config_files json DEFAULT '{}' NOT NULL;           -- path -> text (base and overlay)
ALTER TABLE apps ADD COLUMN redeploys integer DEFAULT 0 NOT NULL;
CREATE TABLE secret_values (id integer PRIMARY KEY AUTOINCREMENT NOT NULL, project_id integer NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name varchar NOT NULL, nonce blob NOT NULL, ciphertext blob NOT NULL, created_at datetime(6) NOT NULL, updated_at datetime(6) NOT NULL);
CREATE UNIQUE INDEX index_secret_values_on_project_id_and_name ON secret_values (project_id, name);
CREATE TABLE unit_reports (id integer PRIMARY KEY AUTOINCREMENT NOT NULL, server_id integer NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
  project_id integer NOT NULL, unit_key varchar NOT NULL, version varchar NOT NULL, fingerprint varchar NOT NULL,
  status varchar NOT NULL, error varchar, reported_at datetime(6) NOT NULL);
CREATE UNIQUE INDEX index_unit_reports_on_server_id_and_unit_key ON unit_reports (server_id, unit_key);
```

`unit_reports.project_id` has no foreign key on purpose: a deleted project's reports must outlive it so removal can tell the project is gone (spec decision 7).

  Queries (sqlc names): `SetProjectDeployMode`, `UpsertSecretValue`, `GetSecretValues :many (project_id, names)`, `DeleteSecretValue`, `UpsertUnitReport`, `DeleteUnitReport`, `ListUnitReportsForServer :many`, `ListUnitReportsForApp :many (project_id, unit_key)`, `SetAppConfigFiles`, `IncrementAppRedeploys`, `ListNodeAssignmentsForServer :many` (assignments joined with apps and projects where `deploy_mode = 'nodes'`, returning app id, service, destination, config_path, config_files, redeploys, version_path, project id, role).

- [ ] **Step 1: Write the failing test** `TestMigrate0002` (migrates a v01 database; `deploy_mode` of an existing project is `ci`; the tables exist).
- [ ] **Step 2: Run it and check it fails.** Run: `cd server && go test ./internal/store/ -run Migrate0002 -v`. Expected: FAIL.
- [ ] **Step 3: Write the migration and queries, then `cd server && go generate ./...`.**
- [ ] **Step 4: Run it.** Run: `cd server && go test -race ./internal/store/...`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add server/internal/store
git commit -m "feat(server): schema for nodes: deploy mode, config text, secret values, unit reports"
```

---

### Task 7: The vault

**Files:**
- Create: `server/internal/vault/vault.go`
- Modify: `server/internal/config/config.go` (read `MERIDIAN_SECRETS_KEY`), `docs/reference/environment.mdx`
- Test: `server/internal/vault/vault_test.go`, `server/internal/config/config_test.go`

**Interfaces:**
- Produces:

```go
type Vault struct{ /* AES-256-GCM */ }
func New(key []byte) (*Vault, error)                                   // len(key) != 32 -> error
func (v *Vault) Seal(projectID int64, name, value string) (nonce, ciphertext []byte, err error)
func (v *Vault) Open(projectID int64, name string, nonce, ciphertext []byte) (string, error)
// AAD is fmt.Sprintf("%d/%s", projectID, name)
```

  `config.Config.SecretsKey []byte`: base64 standard decoding of `MERIDIAN_SECRETS_KEY`, nil when unset. A value that doesn't decode to 32 bytes is a startup error naming the variable and not echoing the value.

- [ ] **Step 1: Write the failing tests:** `TestSealOpenRoundTrip`, `TestOpenWrongProjectFails`, `TestOpenWrongNameFails`, `TestNewRejectsShortKey`, `TestConfigSecretsKeyBadLength` (the error contains `MERIDIAN_SECRETS_KEY` and not the value).
- [ ] **Step 2: Run them and check they fail.** Run: `cd server && go test ./internal/vault/ ./internal/config/ -v`. Expected: FAIL.
- [ ] **Step 3: Implement** with `crypto/aes`, `crypto/cipher` and a random 12-byte nonce.
- [ ] **Step 4: Run them.** Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add server/internal/vault server/internal/config docs/reference/environment.mdx
git commit -m "feat(server): a vault for secret values, keyed by MERIDIAN_SECRETS_KEY"
```

---

### Task 8: Sync keeps config text

**Files:**
- Modify: `server/internal/sync/sync.go` (where apps are upserted)
- Test: `server/internal/sync/sync_test.go`

**Interfaces:**
- Consumes: `SetAppConfigFiles`.
- Produces: after a sync, `apps.config_files` holds `{<config_path>: text}` plus `{<overlay path>: text}` when the app has a destination file. These are exactly the `files` map that `appconfig.Load(files, config_path, destination)` needs. An app whose config failed to parse keeps its last good `config_files`.

- [ ] **Step 1: Write the failing tests:** `TestSyncStoresConfigFiles` (base and overlay texts stored and loadable with `appconfig.Load`), `TestSyncParseErrorKeepsConfigFiles`.
- [ ] **Step 2: Run them and check they fail.** Run: `cd server && go test ./internal/sync/ -run ConfigFiles -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** The blob texts are already in memory before the write transaction; pass them into it.
- [ ] **Step 4: Run.** `cd server && go test -race ./internal/sync/...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): sync keeps each app's config text`.

---

### Task 9: Desired state for one server

**Files:**
- Create: `server/internal/desired/desired.go`
- Test: `server/internal/desired/desired_test.go`

**Interfaces:**
- Consumes: `ListNodeAssignmentsForServer`, `GetSecretValues`, `ListUnitReportsForServer`, the newest release per app (existing releases queries), the vault, `appconfig.Load`, `nodeapi`.
- Produces: `func For(ctx context.Context, q *db.Queries, v *vault.Vault, serverID int64, hostname string) (nodeapi.Desired, error)`.
  - One `Unit` per app (not per role) assigned to the server in a `nodes` project. `Host` is the `hosts:` entry from the parsed config that this server matched during sync (the same hostname rule `sync/servers.go` uses). `Version` is the newest release's version, or `""` without one.
  - `Secrets` holds every name in `cfg.Secrets()` (which includes the registry password name). A missing value leaves the unit out, and the result records `missing` so the API can show it, so a node never runs with an empty secret.
  - `Remove` lists `unit_reports` keys for this server whose status isn't `removed`, whose project still exists and is `nodes`, and that no app of that project now has.
  - `Revision` is `nodeapi.Revision`.

- [ ] **Step 1: Write the failing tests**

```go
func TestForOneUnitPerApp(t *testing.T)           // web+jobs roles on this server -> 1 unit, Files from config_files, Version newest
func TestForOnlyNodesProjects(t *testing.T)       // a ci project's app on the same server -> absent
func TestForOtherServersAppsAbsent(t *testing.T)
func TestForSecretsDecrypted(t *testing.T)        // Secrets["SECRET_KEY_BASE"] == value sealed in vault
func TestForMissingSecretLeavesUnitOut(t *testing.T)
func TestRemoveListsGoneApp(t *testing.T)         // report for "old" in nodes project, no app "old" -> Remove ["old"]
func TestRemoveSkipsCIProject(t *testing.T)       // same, project switched to ci -> Remove empty
func TestRemoveSkipsDeletedProject(t *testing.T)  // report's project_id no longer exists -> Remove empty
func TestRemoveSkipsAlreadyRemoved(t *testing.T)
func TestRevisionChangesWithVersion(t *testing.T)
```

- [ ] **Step 2: Run them and check they fail.** `cd server && go test ./internal/desired/ -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** It's read-only and runs on `ReadDB()`.
- [ ] **Step 4: Run.** Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): desired state for one server's nodes units`.

---

### Task 10: `/agent/desired` and `/agent/reports`

**Files:**
- Create: `server/internal/nodes/handler.go`, `server/internal/nodes/deploys.go`
- Modify: the router where `/agent/snapshots` is mounted (`server/cmd/meridian` or `server/internal/api/api.go`; follow how `ingest.Ingest` is wired)
- Test: `server/internal/nodes/handler_test.go`, `server/internal/nodes/deploys_test.go`

**Interfaces:**
- Consumes: `agents.Find`, `desired.For`, `UpsertUnitReport`, the deploys queries, the live hub's change notice (so pages refresh, as ingest does).
- Produces:
  - `GET /agent/desired`: token check per Global Constraints → `desired.For` → `ETag: "<revision>"`, `304` on match, `Cache-Control: no-store`. Rate: 60 a minute per token.
  - `POST /agent/reports`: same token check, a 256 KiB limit, and validation (status in the four values, key ≤ 100 chars, error ≤ 4 KiB). It upserts `unit_reports` (a `removed` report deletes the row), then `func ApplyDeployStatus(ctx, q, projectID int64, unitKey string, now time.Time) error` updates the newest unfinished `deploys` row of that app by spec decision 8. Answers `202`.

- [ ] **Step 1: Write the failing tests**

```go
func TestDesiredRefusesFleetAndUnboundTokens(t *testing.T) // fleet -> 403, unbound -> 403, revoked -> 403; body has no secret value
func TestDesiredETag304(t *testing.T)
func TestDesiredNoStore(t *testing.T)
func TestReportsUpsertAndRemovedDeletes(t *testing.T)
func TestReportsRejectsBadStatusAndBigBody(t *testing.T) // 400; 413 over 256 KiB
func TestDeployInProgressOnApplying(t *testing.T)
func TestDeploySuccessWhenAllServersSucceed(t *testing.T) // 2 assigned servers; 1 succeeded -> in_progress; both -> completed/success
func TestDeployFailureWhenAnyFails(t *testing.T)
func TestDeployIgnoresReportsForOtherVersion(t *testing.T)
```

- [ ] **Step 2: Run them and check they fail.** `cd server && go test ./internal/nodes/ -v`. Expected: FAIL.
- [ ] **Step 3: Implement.** Writes go through `Store.WriteTx`.
- [ ] **Step 4: Run** `cd server && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): nodes read desired state and report what they did`.

---

### Task 11: Actions and settings in nodes mode

**Files:**
- Modify: `server/internal/actions/actions.go` (`Redeploy`), `server/internal/api/secrets.go` (`putSecret`), `server/internal/api/settings.go` or `projects.go` (the project update handler), `server/internal/sync/runs.go` (skip `nodes` projects), `server/api/openapi.yaml` (`deploy_mode` on project read and update; `SecretInfo.stored_in: github|meridian`; regenerate)
- Test: `server/internal/actions/actions_test.go`, `server/internal/api/projects_test.go`, `server/internal/api/api_test.go`, `server/internal/sync/runs_test.go`

**Interfaces:**
- Produces:
  - `Redeploy` on a `nodes` app runs `IncrementAppRedeploys` and records a `deploys` row (kind `redeploy`, the current version), with no `workflow_dispatch`. The notice reads "Asked the servers to deploy %s again."
  - `putSecret` on a `nodes` project seals with the vault and calls `UpsertSecretValue` instead of `Git.PutSecret`, then marks it set as today.
  - Setting `deploy_mode: nodes` without a configured vault → `422`, error "Set MERIDIAN_SECRETS_KEY before deploying with nodes." Switching modes records an event.
  - Workflow runs are not polled for `nodes` projects.

- [ ] **Step 1: Write the failing tests:** `TestRedeployNodesBumpsCounter`, `TestPutSecretNodesStoresInVault` (the fake GitHub receives no secret), `TestDeployModeNeedsSecretsKey`, `TestRunsSkipNodesProjects`.
- [ ] **Step 2: Run them and check they fail.** Expected: FAIL.
- [ ] **Step 3: Implement**, then `cd server && go generate ./...`.
- [ ] **Step 4: Run** `cd server && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): redeploy, secrets and runs follow a project's deploy mode`.

---

### Task 12: "Image" as a New app kind

**Files:**
- Modify: `server/internal/actions/newapp.go` (`Kinds`, `Ports`, `Descriptions`; no Dockerfile instructions or source repo for `image`), `server/internal/templates/kaji/app.yml` if it branches on kind, `server/api/openapi.yaml`, `web/app/(shell)/apps/new/form.tsx`
- Test: `server/internal/actions/actions_test.go` (or the New app tests next to it), `web/app/(shell)/apps/new/*.test.tsx` if the form has tests

**Interfaces:**
- Produces: `Kinds = {"image", "static", "node", "rails", "other"}`. For `image`, the user gives the image reference without a tag (validated as Kaji does: no tag or digest), the first version (tag), the port (required, no default), the hostname and the host(s). The PR body says nothing about Dockerfiles or CI when the project is `nodes`.

- [ ] **Step 1: Write the failing tests:** `TestNewAppImageKind` (the proposed config loads with `appconfig.Load`; no `meridian.source_repo` label; the PR body has no Dockerfile notes), `TestNewAppImageNeedsPort`, `TestNewAppImageRejectsTag`.
- [ ] **Step 2: Run them and check they fail.** Expected: FAIL.
- [ ] **Step 3: Implement** the server side, then the form field changes (the image field replaces "source repository" when kind is `image`).
- [ ] **Step 4: Run** `cd server && go test -race ./...` and `cd web && pnpm generate && pnpm typecheck && pnpm test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: New app takes a ready-made image`.

---

### Task 13: The web app shows nodes

**Files:**
- Modify: the project settings page under `web/app/(shell)/projects/`, `web/app/(shell)/secrets/`, the app page under `web/app/(shell)/apps/`; `server/api/openapi.yaml` and `server/internal/api/apps.go` for per-server unit status on an app
- Test: the colocated `*.test.tsx`; `web/e2e` if a project-settings spec exists

**Interfaces:**
- Produces:
  - A project setting "Deploy with: CI (GitHub Actions) / Meridian's servers", shown with the vault error from Task 11.
  - On the secrets page, each secret says where its value lives ("in GitHub" / "in Meridian, encrypted").
  - On the app page in nodes mode, one line per server: status, version, when, and the error text if failed; plus a line naming any missing secret from Task 9.
  - `AppDetail.units: [{server, status, version, reported_at, error}]` in the API.

- [ ] **Step 1: Write the failing tests** for the API field (`TestAppDetailUnits`) and each component's rendering (status words, error shown, missing secret shown).
- [ ] **Step 2: Run them and check they fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): deploy mode setting, where secrets live, per-server deploy status`.

---

### Task 14: The lab runs nodes, end to end

**Files:**
- Modify: `bin/lab` (a `nodes` subcommand that starts `kaji node` on each lab server with that server's agent token, `KAJI_TORII_IMAGE=open-registry:5000/meridian-torii:lab`, the Docker socket and `/etc/hostname` mounted), `lab/README.md`
- Create: `lab/kaji/hello.yml` (an `image` kind app on two lab servers), `script/lab-nodes-e2e.sh`

**Interfaces:**
- Produces: `bin/lab nodes` builds `kaji/Dockerfile` as `open-registry:5000/meridian-kaji:lab`, pushes it, and runs it on every server.

  `script/lab-nodes-e2e.sh` drives Meridian's API: it switches the test project to `nodes`, sets the secret, deploys `hello` v1, waits until both servers report `succeeded` (timeout 180 s), checks `curl -H 'Host: hello.lab' http://<server>/` answers 200 on both, deploys v2 and waits again, rotates the secret and redeploys, checks the new value is served, then removes `hello.yml` from Git and waits until both servers report `removed` and the container is gone.

- [ ] **Step 1: Run the script before the lab change.** Expected: FAIL at "bin/lab nodes: unknown command".
- [ ] **Step 2: Implement `bin/lab nodes` and the app config.**
- [ ] **Step 3: Run** `bin/lab up && bin/lab agents && bin/lab nodes && script/lab-nodes-e2e.sh`. Expected: it ends with `nodes e2e: ok`.
- [ ] **Step 4: Commit** `chore(lab): kaji node on the lab fleet, with an end-to-end check`.

---

### Task 15: Docs and decisions

**Files:**
- Modify: `README.md` (principles 2–4 and "How it works": two deploy paths), `contributing/architecture.md` (a "Nodes" section: desired, reports, removal rule), `contributing/decisions.md` (decisions 62 to 66: deploy mode per project, kaji node reconciles, Meridian keeps encrypted secret values for nodes, explicit removal, status from reports), `docs/concepts/how-it-works.mdx`, `docs/concepts/servers-and-agents.mdx`
- Create: `docs/guides/deploy-with-nodes.mdx` (and add it to `docs/docs.json` navigation)

- [ ] **Step 1: Write the pages.** The guide covers: set `MERIDIAN_SECRETS_KEY`, switch the project, run `ghcr.io/bigint/meridian-kaji` on each server with the server's agent token (a full `docker run` line with the socket, `/etc/hostname` and a state volume), deploy, and what happens when Meridian is down.
- [ ] **Step 2: Check.** Run `bin/docs`. Expected: the pages build with no broken links.
- [ ] **Step 3: Commit** `docs: deploy with Meridian's servers, no CI`.

---

## Order and parallelism

Tasks 1 → 2 → 3 → 4 → 5 are the Kaji chain. Tasks 6 → 7 → 8 → 9 → 10 → 11 are the server chain, and Task 9 needs Task 3 (`nodeapi`). Tasks 12 and 13 need Task 11. Task 14 needs everything. Task 15 can go last or alongside Task 14.
