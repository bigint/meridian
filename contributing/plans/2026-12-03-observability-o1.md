# Observability O1: storage, logs and the explorer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An operator connects a ClickHouse database in Settings → Observability. From then on, every node stores every service's runtime logs and Meridian stores build logs. A project's Observability tab queries them with MQL, showing a histogram, a table, a row detail, Load newer and Oldest in range.

**Architecture:**
- **Meridian keeps the settings in SQLite**, with passwords sealed, and owns the ClickHouse schema.
- **Each node's agent reads its settings** from the body of the `202` that answers its snapshot. A new shipper follows every Meridian-labelled container and writes batches straight to ClickHouse with the insert-only login.
- **Meridian compiles MQL to parameterized SQL** and runs it with its own login. The web app renders the results.

**Tech Stack:**
- Go: server, agent and kaji. ClickHouse is reached over its HTTP interface with `net/http`, with no client library.
- SQLite with sqlc, oapi-codegen, Next.js.
- ClickHouse 25.8 in tests, run in Docker.

**Spec:** `contributing/specs/2026-12-03-observability-design.md` (milestone O1)

**Prerequisite:** Tasks 9, 11, 12 and 13 of `contributing/plans/2026-12-03-self-hosted-railway-m1.md` are merged:
- Task 9: build jobs and `POST /agent/builds/{id}/log`
- Task 11: `nodeapi.Unit`
- Task 12: `configFor`
- Task 13: the project, service and deployment pages

## Global Constraints

- **Only the `logs` and `build_logs` sources exist in O1.** Every other source name parses and fails with `E_SOURCE_NOT_COLLECTED`. `rollup`, `|` stages and arithmetic fail with `E_NOT_SUPPORTED_YET`.
- **ClickHouse objects:**
  - Tables: `meridian_schema`, `logs`, `build_logs`.
  - Every table: `PARTITION BY toDate(ts)`, `ORDER BY (project_id, service_id, ts)`, `SETTINGS non_replicated_deduplication_window = 1000`.
  - `logs` and `build_logs` keep the event retention: `TTL toDateTime(ts) + toIntervalDay(<days>)`.
- **Retention:** events default to 14 days, from 1 to 365. Metrics default to 90 days, from 1 to 365. The metrics value is stored now and used from O2.
- **ClickHouse URL:** `http://` only for an address in `10.210.0.0/16`, otherwise `https://`.
- **Shipping limits:**
  - A batch goes at 1 s, 1 MiB or 10,000 rows, whichever comes first.
  - Retries back off up to 1 minute.
  - Each container ships at most 1 MiB/s, averaged over 10 s.
  - Lines are cut at 8 KiB.
  - JSON attributes: at most 64 keys, 1 KiB per value.
- **Agent state:** the shipper saves its positions in `/var/lib/meridian-agent/ship.json`.
- **Container labels:** `meridian.project`, `meridian.service` and `meridian.deployment`, each a decimal ID.
- **Levels** are `debug`, `info`, `warn` and `error`, worked out in this order:
  1. a JSON line's `level`, `severity` or `lvl` field
  2. a leading `DEBUG`, `INFO`, `WARN`/`WARNING` or `ERROR`/`FATAL`/`PANIC` word
  3. otherwise `info` for stdout and `error` for stderr

  The agent and the server share the fixture `agent/testdata/log-levels.json`.
- **Query limits:**
  - ClickHouse settings: `readonly=2`, `max_execution_time=15`, `max_memory_usage=1073741824`
  - at most 1,000 rows per page
  - about 120 histogram steps
- **Values only ever reach ClickHouse as query parameters** (`{name:Type}` placeholders and `param_<name>`). Never as SQL text.
- **Copy:** `Only live lines. Connect ClickHouse in Settings → Observability to keep history.`
- **Checks:**
  - `bin/ci` passes at the end of every task that touches code.
  - `script/clickhouse-test.sh` passes at the end of every task that touches `server/internal/clickhouse`, `server/internal/mql` or `server/internal/obs`.
  - Tests are lean: the tests this plan names.

## Review Focus

1. **ClickHouse is down for minutes while a service logs.** Live logs keep working. Once ClickHouse is back, every line arrives exactly once.
   - Test: `TestShipperOutageStoresEachLineOnce` (Task 6).
2. **The agent restarts while a service logs.** It resumes from `ship.json` and loses nothing.
   - Test: `TestShipperResumesFromState` (Task 6).
3. **A query value contains quotes or SQL**, such as `logs{service="a' OR 1=1"}` or `@x'y=1`. It is passed as a parameter and matches nothing, or fails as an unknown service.
   - Test: `TestCompileNeverInlinesValues` (Task 8).
4. **The range starts before the oldest stored data.** The result says `W_RANGE_SHORTENED` and reads from the oldest day. A range that ends before it fails with `E_RANGE_BEFORE_RETENTION`.
   - Test: `TestCompileClampsToRetention` (Task 8).
5. **A service is renamed or deleted.** Its rows keep showing. A deleted service shows as `deleted service <id>`.
   - Test: `TestQueryNamesDeletedService` (Task 9).

---

### Task 1: The ClickHouse client and schema

**Files:**
- Create:
  - `server/internal/clickhouse/{conn.go,schema.go,check.go,conn_test.go,integration_test.go}`
  - `script/clickhouse-test.sh`
- Modify: `bin/ci` (adds the step `Server: ClickHouse integration`, which runs the script)

**Interfaces:**
- Produces:
  ```go
  type Conn struct {
      URL, Database, User, Password string
      HTTP *http.Client // nil means a client with a 30 s timeout
  }
  type Options struct {
      Params   map[string]string // sent as param_<name>
      Settings map[string]string // sent as URL query settings
  }
  type Error struct{ Code int; Message string } // parsed from "Code: N. DB::Exception: ..."
  func (c *Conn) Exec(ctx context.Context, sql string, o Options) error
  func (c *Conn) Select(ctx context.Context, sql string, o Options, row func(line []byte) error) error // FORMAT JSONEachRow, streamed
  func (c *Conn) Insert(ctx context.Context, table string, gzippedJSONEachRow []byte, dedupToken string) error
  func IsAccessDenied(err error) bool // Code 497
  const SchemaVersion = 1
  func Migrate(ctx context.Context, c *Conn, eventDays int) error
  func SetRetention(ctx context.Context, c *Conn, eventDays int) error // ALTER TABLE … MODIFY TTL on logs and build_logs
  func Truncate(ctx context.Context, c *Conn) error                    // logs, build_logs
  func GrantSQL(database, meridianUser, nodesUser string) string
  type CheckError struct{ Field, Reason string } // Field is "url", "meridian_user" or "nodes_user"
  func Check(ctx context.Context, meridian, nodes *Conn, eventDays int) error // runs Migrate, then probes nodes
  ```
- `Insert` posts to `?query=INSERT INTO <table> FORMAT JSONEachRow`, with `Content-Encoding: gzip`, `date_time_input_format=best_effort`, `insert_deduplicate=1` and `insert_deduplication_token`.
- `Migrate` creates `meridian_schema (version UInt32, applied_at DateTime) ENGINE = MergeTree ORDER BY version`. It applies each version above the stored one, in order. Version 1 creates:
  - `logs`:
    - `ts DateTime64(9, 'UTC')`
    - `project_id`, `service_id`, `deployment_id` and `server_id`, each `UInt64`
    - `replica LowCardinality(String)`
    - `stream Enum8('stdout' = 1, 'stderr' = 2, 'notice' = 3)`
    - `level Enum8('debug' = 1, 'info' = 2, 'warn' = 3, 'error' = 4)`
    - `message String`
    - `attributes Map(LowCardinality(String), String)`
    - `INDEX message_tokens message TYPE tokenbf_v1(32768, 3, 0) GRANULARITY 4`
  - `build_logs`: the same columns without `server_id`, `replica`, `stream` and `attributes`.
- `GrantSQL` returns this SQL, with the names filled in:
  ```sql
  CREATE USER <meridian> IDENTIFIED BY '…';
  GRANT SELECT, CREATE TABLE, ALTER TABLE, TRUNCATE ON <db>.* TO <meridian>;
  GRANT INSERT ON <db>.build_logs TO <meridian>;
  GRANT INSERT ON <db>.meridian_schema TO <meridian>;
  CREATE USER <nodes> IDENTIFIED BY '…';
  GRANT INSERT ON <db>.logs TO <nodes>;
  GRANT INSERT ON <db>.http TO <nodes>;
  GRANT INSERT ON <db>.metrics TO <nodes>;
  GRANT INSERT ON <db>.spans TO <nodes>;
  GRANT INSERT ON <db>.dns TO <nodes>;
  GRANT INSERT ON <db>.flows TO <nodes>;
  ```
  Granting now on tables that later milestones create means operators don't have to grant again.
- `Check`:
  - The nodes' login inserting an empty body into `logs` must succeed.
  - The nodes' login running `SELECT 1 FROM logs LIMIT 0` must fail with access denied. Otherwise it returns `CheckError{"nodes_user", "This login can read data. Nodes need a login that can only insert."}`.
  - Connection failures return `CheckError{"url", <the error>}`.
- `script/clickhouse-test.sh`:
  - runs `clickhouse/clickhouse-server:25.8` on a free port
  - creates database `meridian_test` and both logins with `GrantSQL`
  - exports `MERIDIAN_TEST_CLICKHOUSE=http://localhost:<port>` and the logins
  - runs `cd server && go test -run Integration ./internal/clickhouse ./internal/mql ./internal/obs`
  - removes the container

  Integration tests skip when `MERIDIAN_TEST_CLICKHOUSE` is unset.

- [ ] **Step 1: Write the tests.**
  - `TestErrorParsesCode` (fake server): a body `Code: 497. DB::Exception: …` gives `Error{Code: 497}`, and `IsAccessDenied` is true.
  - `TestSelectSendsParamsAndSettings` (fake server): the request has `param_service=7` and `readonly=2`, and the SQL holds no `7`.
  - `TestIntegrationMigrateTwiceIsNoop`: `meridian_schema` holds one row with version `1`.
  - `TestIntegrationInsertDedups`: the same batch inserted twice with one token gives one row.
  - `TestIntegrationCheckRefusesReadingNodesLogin`: with the Meridian login passed as the nodes' login, `Check` returns `CheckError{Field: "nodes_user"}`.
  - `TestIntegrationSetRetention`: `SHOW CREATE TABLE logs` contains `toIntervalDay(30)`.
- [ ] **Step 2: Run** `cd server && go test ./internal/clickhouse` and `script/clickhouse-test.sh`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `script/clickhouse-test.sh` and `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): a ClickHouse client and Meridian's observability schema`

---

### Task 2: Observability settings in Meridian

**Files:**
- Create:
  - `server/internal/store/migrations/0002_observability.sql`
  - `server/internal/store/queries/observability.sql`
  - `server/internal/obs/{settings.go,settings_test.go}`
  - `server/internal/api/observability.go`, `observability_test.go`
- Modify: `server/api/openapi.yaml`, `server/internal/api/api.go`, `server/cmd/meridian/main.go` (Deps)

**Interfaces:**
- Consumes: Task 1's `Conn`, `Check`, `SetRetention`, `Truncate` and `GrantSQL`, and `vault.SealGlobal`/`OpenGlobal`.
- Migration:
  - adds the table `observability (id integer PRIMARY KEY CHECK (id = 1), url varchar NOT NULL, database varchar NOT NULL, meridian_user varchar NOT NULL, nodes_user varchar NOT NULL, event_days integer NOT NULL, metric_days integer NOT NULL, updated_at datetime(6) NOT NULL)`
  - adds `servers.collect_health json`
  - Passwords are stored in `global_secrets` as `clickhouse.meridian_password` and `clickhouse.nodes_password`.
- Produces:
  ```go
  type Settings struct {
      On bool
      URL, Database, MeridianUser, MeridianPassword, NodesUser, NodesPassword string
      EventDays, MetricDays int
  }
  func Load(ctx context.Context, st *store.Store, v *vault.Vault) (Settings, error) // On is false with no row
  func (s Settings) Meridian() *clickhouse.Conn
  func (s Settings) Nodes() *clickhouse.Conn
  func Validate(s Settings) map[string]string // field → message; URL rule and day ranges from Global Constraints
  ```
- Endpoints (signed-in users):
  - `GET /api/settings/observability`:
    - The response is `{on, url, database, meridian_user, nodes_user, event_days, metric_days, meridian_password_set, nodes_password_set, grant_sql, nodes: [{server_id, name, logs: {on, last_batch_at, dropped_last_hour, error}}]}`.
    - Passwords are never returned.
    - `grant_sql` uses the entered names, or `meridian` and `meridian_nodes` when none are entered.
  - `PUT /api/settings/observability`:
    - Body: `{url, database, meridian_user, meridian_password?, nodes_user, nodes_password?, event_days, metric_days}`. A missing password keeps the stored one.
    - Runs `Validate`, then `clickhouse.Check`, then stores the settings.
    - When `event_days` changed, it runs `SetRetention`.
    - Answers `422 {errors: {field: message}}` on any failure, and stores nothing.
    - Records an event: `observability.connected` the first time, `observability.changed` after that.
  - `DELETE /api/settings/observability`: deletes the row and both secrets, and records `observability.disconnected`.
  - `POST /api/settings/observability/truncate {confirm}`: `confirm` must equal the database name, or it answers `422`. Runs `Truncate` and records `observability.truncated`.

- [ ] **Step 1: Write the tests.**
  - `TestValidateRejectsPlainHTTPOffMesh`: `http://example.com:8123` fails and `http://10.210.0.5:8123` passes.
  - `TestPutStoresNothingWhenCheckFails` (fake ClickHouse answering `Code: 516`): `422` with `errors.url`, and `Load` gives `On == false`.
  - `TestPutKeepsPasswordWhenOmitted`.
  - `TestGetNeverReturnsPasswords`: the JSON body contains neither password.
  - `TestTruncateNeedsDatabaseName`.
- [ ] **Step 2: Run** `cd server && go test ./internal/obs ./internal/api`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): connect a ClickHouse database in Settings → Observability`

---

### Task 3: Agents get their collection settings and report health

**Files:**
- Modify:
  - `server/internal/ingest/{handler.go,service.go,snapshot.go,ingest_test.go}`
  - `agent/{agent.go,agent_test.go}`
- Create: `agent/collect.go`

**Interfaces:**
- Consumes: Task 2's `obs.Load`.
- The ingest `202` now has a JSON body for a token bound to a server:
  ```json
  {"collect": {"on": true, "server_id": 4, "url": "…", "database": "…", "user": "…", "password": "…"}}
  ```
  When observability is off, the body is `{"collect": {"on": false}}`. A fleet token with no server gets `{"collect": {"on": false}}`.
  - `ingest.Service` gains `Collect func(ctx context.Context, serverID int64) (CollectAnswer, error)`. `main.go` wires it to `obs.Load`, cached for 10 s.
- The snapshot gains an optional `"collect": {"logs": {"on": bool, "last_batch_at": RFC3339 or null, "dropped_last_hour": int, "error": string}}`. `error` is at most 4 KiB. `apply` stores it as `servers.collect_health`.
- The agent:
  ```go
  type collectConfig struct {
      On       bool   `json:"on"`
      ServerID int64  `json:"server_id"`
      URL      string `json:"url"`
      Database string `json:"database"`
      User     string `json:"user"`
      Password string `json:"password"`
  }
  ```
  - `tick` decodes the `202` body and sends the config to `a.collect chan collectConfig` only when it changed. A `202` with no body means unchanged, for older servers.
  - With `MERIDIAN_LOGS` off, the agent ignores `on: true` and reports `logs.on = false` with `error: "MERIDIAN_LOGS is off on this agent"`.

- [ ] **Step 1: Write the tests.**
  - `TestAcceptedBodyCarriesCollect`: with settings on, the body has the nodes' login and the token's server ID.
  - `TestFleetTokenCollectOff`.
  - `TestSnapshotStoresCollectHealth`.
  - `TestAgentAppliesChangedCollectOnce` (agent): two identical answers send one config.
  - `TestAgentLogsOffOverridesCollect`.
- [ ] **Step 2: Run** `cd server && go test ./internal/ingest` and `cd agent && go test ./...`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: agents learn where to ship logs and report how it goes`

---

### Task 4: Containers carry Meridian's IDs

**Files:**
- Modify:
  - `kaji/nodeapi/nodeapi.go` (`Unit.Project int64 \`json:"project"\``)
  - `server/internal/desired/desired.go` (fills it)
  - `kaji/internal/node/unit.go` (`configFor` sets `cfg.Labels`)
- Test: `kaji/internal/node/unit_test.go`, `server/internal/desired/desired_test.go`

**Interfaces:**
- Produces: the labels `meridian.project`, `meridian.service` and `meridian.deployment` on every container of a unit, as decimal strings. They come from `appconfig.Config.Labels`, which `deploy` already copies onto containers ([run.go:542](../../kaji/internal/deploy/run.go)).

- [ ] **Step 1: Write the tests.**
  - `TestConfigForUnitLabels`: `Unit{Project: 3, Service: 7, Deployment: 42}` gives exactly those three labels.
  - `TestDesiredUnitHasProject`.
- [ ] **Step 2: Run** `cd kaji && go test ./internal/node` and `cd server && go test ./internal/desired`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(kaji): service containers carry Meridian's project, service and deployment`

---

### Task 5: Levels and attributes from a log line

**Files:**
- Create:
  - `agent/{level.go,level_test.go}`
  - `agent/testdata/log-levels.json`
  - `server/internal/obs/{level.go,level_test.go}`

**Interfaces:**
- Produces:
  - Agent: `func parseLine(message, stream string) (level string, attrs map[string]string)`.
  - Server: `func Level(message, stream string) string`. Build logs keep no attributes, and their stream is `stdout`.
  - Attribute rules:
    - Only a message that is a JSON object yields attributes.
    - Nested objects are flattened with dots, such as `{"http":{"status":500}}` → `http.status: "500"`.
    - Arrays and other non-strings keep their JSON text.
    - At most 64 keys (the first 64 in the line's order), each value cut at 1 KiB.
    - When the JSON has `msg` or `message`, that key stays in `attrs` too.
- The fixture is an array of `{message, stream, level, attrs}` cases. Both tests read it: the agent at `testdata/log-levels.json`, the server at `../../../agent/testdata/log-levels.json`. Cases include:
  - `{"level":"WARN"}` → `warn`
  - `{"severity":"error"}` → `error`
  - `ERROR: boom` → `error`
  - `WARNING disk` → `warn`
  - `panic: x` on stderr → `error`
  - `hello` on stdout → `info`
  - `hello` on stderr → `error`
  - `{"lvl":"debug"}` → `debug`
  - a JSON line with 100 keys → 64 attributes
  - `INFOrmation` on stdout → `info` from rule 3, not the prefix rule, since the prefix must be a whole word

- [ ] **Step 1: Write** `TestParseLineFixture` (agent) and `TestLevelFixture` (server), both table-driven from the fixture.
- [ ] **Step 2: Run** `cd agent && go test -run ParseLine ./...` and `cd server && go test ./internal/obs -run Level`. Expected: FAIL.
- [ ] **Step 3: Implement both.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: log levels and JSON attributes, one rule in agent and server`

---

### Task 6: The agent ships runtime logs to ClickHouse

**Files:**
- Create: `agent/{chwriter.go,chwriter_test.go,shipper.go,shipper_test.go,shipstate.go,ratecap.go,ratecap_test.go}`
- Modify:
  - `agent/main.go` (starts the shipper on the first `collect` with `on: true`, and stops it on `on: false`)
  - `agent/Dockerfile` (declares `VOLUME /var/lib/meridian-agent`)
  - `install.sh`: the agent's `docker run` mounts `/var/lib/meridian-agent`

**Interfaces:**
- Consumes: Task 3's `collectConfig`, Task 4's labels, Task 5's `parseLine`, and the agent's existing `dockerClient.logs(ctx, id, follow, tail, since)` and `readLogs`.
- Produces:
  ```go
  type logRow struct { // JSON names are the ClickHouse columns
      TS           string            `json:"ts"` // RFC3339Nano, UTC
      ProjectID    int64             `json:"project_id"`
      ServiceID    int64             `json:"service_id"`
      DeploymentID int64             `json:"deployment_id"`
      ServerID     int64             `json:"server_id"`
      Replica      string            `json:"replica"` // the container's first 12 hex digits
      Stream       string            `json:"stream"`
      Level        string            `json:"level"`
      Message      string            `json:"message"`
      Attributes   map[string]string `json:"attributes"`
  }
  type chWriter struct{ /* one table */ }
  func newCHWriter(cfg collectConfig, table string, client *http.Client, now func() time.Time) *chWriter
  func (w *chWriter) add(row []byte, container string, ts time.Time)
  func (w *chWriter) run(ctx context.Context, accepted func(marks map[string]time.Time))
  func (w *chWriter) health() logsHealth // feeds Task 3's snapshot field
  type shipState struct{ /* container id → last accepted ts */ }
  func loadShipState(path string) (*shipState, error) // a missing file is empty state
  func (s *shipState) save() error                     // write to a temp file, then rename
  type rateCap struct{ /* token bucket: 10 MiB capacity, 1 MiB/s refill */ }
  func (r *rateCap) allow(n int, now time.Time) bool
  type shipper struct{ /* … */ }
  func newShipper(docker *dockerClient, w *chWriter, state *shipState, self string, serverID int64, log *slog.Logger, now func() time.Time) *shipper
  func (s *shipper) run(ctx context.Context)
  ```
- Batching:
  - A batch is gzipped JSONEachRow.
  - Its dedup token is `<container of the first row>-<first ts>-<last ts>-<rows>`.
  - A failed batch is retried unchanged, with backoff 1 s, 2 s, 4 s … up to 60 s.
  - While a batch is failing, `add` blocks the caller, so followers stop reading Docker and Docker's log files hold the lines.
  - After acceptance, `accepted` gets each container's newest ts, and the shipper saves `ship.json`.
- Following:
  - The shipper lists containers every 5 s and follows each one that carries the three labels and isn't the agent itself.
  - It reads `docker logs --follow --timestamps --since <saved ts>`, or from the container's start when there is no saved position.
  - Lines whose ts is at or before the saved ts are skipped.
  - A stopped container is followed to EOF, then its position is kept for 24 h.
- Dropping:
  - Lines over the rate cap are dropped.
  - Once a second at most, a `notice` row says `<n> lines not stored: the service logged faster than 1 MiB/s`, with level `warn`.
  - When the saved ts is older than the first line Docker still has, a notice row says `Lines from <saved ts> to <first ts> were lost: Docker rotated them before they were stored`.
- Health: `last_batch_at`, `dropped_last_hour` (a sliding hour) and `error` (the last failure, cleared on success).

- [ ] **Step 1: Write the tests** with the fake Docker in `agent/testdata` and an `httptest` ClickHouse.
  - `TestCHWriterFlushesAtRowsBytesOrSecond`.
  - `TestCHWriterRetriesSameBatchSameToken`.
  - `TestRateCapAveragesOverTenSeconds`: 10 MiB passes in one burst, and the next byte waits about 1 s.
  - `TestShipperOutageStoresEachLineOnce`: ClickHouse answers `503` three times, then `200`. Every line is stored once, in order, and `health().error` is cleared.
  - `TestShipperResumesFromState`: after a restart with `ship.json`, no line before the saved ts is sent again, and none after it is missing.
  - `TestShipperSkipsUnlabelledAndSelf`.
  - `TestShipperNoticesRotationGap`.
  - `TestShipperCutsLongLines`: a 20 KiB line is stored as 8 KiB.
- [ ] **Step 2: Run** `cd agent && go test -race ./...`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(agent): ship every service's logs to ClickHouse, resuming after outages`

---

### Task 7: Build logs to ClickHouse

**Files:**
- Create: `server/internal/obs/{sink.go,sink_test.go}`
- Modify: `server/internal/buildjobs/handler.go` (calls the sink), `server/cmd/meridian/main.go`

**Interfaces:**
- Consumes: Task 1's `Insert`, Task 2's `Load`, Task 5's `Level`.
- Produces:
  ```go
  type Sink struct{ /* batches build_logs rows; flushes at 1 s or 1 MiB */ }
  func NewSink(load func(ctx context.Context) (Settings, error), now func() time.Time, log *slog.Logger) *Sink
  func (s *Sink) BuildLog(projectID, serviceID, deploymentID int64, text string, at time.Time) // one row per line
  func (s *Sink) Run(ctx context.Context)
  ```
- When observability is off, `BuildLog` returns at once.
- A failed batch is retried up to 3 times, then dropped and logged. The SQLite tail stays the build log's record.
- Each line gets its own timestamp: `at` plus its index in nanoseconds, so lines keep their order.

- [ ] **Step 1: Write the tests.**
  - `TestSinkOffDoesNothing`.
  - `TestSinkLinesKeepOrderAndLevel`: `"Step 1\nERROR: x"` gives two rows in order, the second at level `error`.
  - `TestIntegrationBuildLogsQueryable`.
- [ ] **Step 2: Run** `cd server && go test ./internal/obs ./internal/buildjobs`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `script/clickhouse-test.sh` and `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): build logs are stored in ClickHouse too`

---

### Task 8: MQL: parse and compile row queries

**Files:**
- Create:
  - `server/internal/mql/{lex.go,parse.go,ast.go,compile.go,errors.go}`
  - `server/internal/mql/{parse_test.go,compile_test.go,integration_test.go}`

**Interfaces:**
- Produces:
  ```go
  type Query struct {
      Source string // "logs" | "build_logs"
      Filter []Term
      Search []string // words or quoted phrases
  }
  type Term struct {
      Not  bool
      Or   []Term // set for a parenthesized group
      Name string // label, or "@attr"
      Op   string // = != =~ !~ > >= < <=
      Value string
  }
  type Error struct {
      Code    string // E_SYNTAX, E_UNKNOWN_SOURCE, E_SOURCE_NOT_COLLECTED, E_NOT_SUPPORTED_YET, E_UNKNOWN_NAME, E_UNKNOWN_SERVICE, E_RANGE_BEFORE_RETENTION, E_BAD_REGEX
      Message string
      Pos     int // byte offset in the query
  }
  type Warning struct{ Code, Message string } // W_RANGE_SHORTENED
  func Parse(text string) (*Query, error)
  type Scope struct {
      ProjectID int64
      From, To  time.Time
      Oldest    time.Time // now minus the event retention
      Limit     int       // at most 1000
      Before    *Cursor
      After     *Cursor // for Load newer
      Resolve   func(name, value string) (string, error) // service name → id; deployment and replica short forms
  }
  type Cursor struct{ TS time.Time; Hash uint64 }
  type Statement struct {
      SQL    string
      Params map[string]string
  }
  type Compiled struct {
      Rows      Statement // the page of rows
      Histogram Statement // counts per step by level, over the whole range
      Step      time.Duration
      From      time.Time // after clamping to retention
      Warnings  []Warning
  }
  func Compile(q *Query, s Scope) (*Compiled, error)
  ```
- Grammar for O1: the spec's decision 24 up to `search`. A query of words alone is `logs` with that search. Parsing `rollup` or `|` returns `E_NOT_SUPPORTED_YET`.
- Names:
  - `logs`: `service`, `deployment`, `replica`, `level`, `stream`, and `@attr`.
  - `build_logs`: `service`, `deployment`, `level`.
  - Any other name returns `E_UNKNOWN_NAME`, listing the valid ones.
- Compiling:
  - Rows are ordered by `ts DESC, cityHash64(replica, message) DESC`, and the cursor is keyset on that pair.
  - `=~` and `!~` use `match()`, with the pattern as a parameter. An RE2 syntax error is caught before running, with Go's `regexp/syntax`, and returns `E_BAD_REGEX`.
  - Search words use `positionCaseInsensitive(message, {p:String}) > 0`, all of them ANDed.
  - `@attr` reads `attributes[{k:String}]`.
- The histogram groups `count()` by `toStartOfInterval(ts, INTERVAL <step> SECOND)` and `level`. The step is the range divided by 120, rounded up to one of 1 s, 5 s, 10 s, 30 s, 1 m, 5 m, 10 m, 30 m, 1 h, 3 h, 6 h, 12 h or 1 d. The step is the one number placed in SQL text, since it comes from that fixed list.

- [ ] **Step 1: Write the tests.**
  - `TestParseExamples`, table-driven:
    - `logs{service=api level=error}`
    - `logs{not stream=stdout}`
    - `logs{(level=warn or level=error)} "time out"`
    - `logs{@user.id=42}`
    - `build_logs{deployment=12}`
    - `timeout db` (search on `logs`)
  - `TestParseErrorsHavePosition`:
    - `logs{level=}` gives `E_SYNTAX` at offset 11.
    - `http` gives `E_SOURCE_NOT_COLLECTED`.
    - `logs rollup count` gives `E_NOT_SUPPORTED_YET`.
  - `TestCompileNeverInlinesValues`: for `logs{service="a' OR 1=1" @x'y="1"}` and the search `"; DROP TABLE logs"`, no user text appears in `SQL`.
  - `TestCompileClampsToRetention`:
    - From 30 days ago with 14-day retention gives `W_RANGE_SHORTENED`, and `Compiled.From` equals `Oldest`.
    - A range ending 20 days ago gives `E_RANGE_BEFORE_RETENTION`.
  - `TestCompileStepFromRange`: 15 minutes gives 10 s, and 30 days gives 6 h.
  - `TestIntegrationQueryRoundTrip`: insert rows, then query `logs{level=error} boom`. Only the matching rows come back, newest first, and two pages joined by the cursor equal one big page.
- [ ] **Step 2: Run** `cd server && go test ./internal/mql`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `script/clickhouse-test.sh` and `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): MQL row queries over logs and build logs`

---

### Task 9: The query API

**Files:**
- Create: `server/internal/api/{query.go,query_test.go}`
- Modify: `server/api/openapi.yaml`, `server/internal/api/api.go`

**Interfaces:**
- Consumes: Task 8's `Parse` and `Compile`, Task 1's `Select`, Task 2's `Load`.
- Produces:
  - `POST /api/projects/{id}/query`:
    - Body: `{query, from, to, before?, after?}`. Cursors are opaque base64 strings of `Cursor`.
    - With observability off, it answers `409 {code: "E_OBSERVABILITY_OFF"}`.
    - A parse or compile error answers `422 {code, message, pos}`.
    - Otherwise `200`:
      ```json
      {
        "kind": "rows",
        "source": "logs",
        "columns": ["ts", "service", "deployment", "replica", "level", "stream", "message", "attributes"],
        "rows": [{"ts": "…", "service": {"id": 7, "name": "api"}, "deployment": {"id": 42, "short": "d42"},
                  "replica": {"id": "1913dbd7c0aa", "server": "web-1"}, "level": "error", "stream": "stderr",
                  "message": "…", "attributes": {}}],
        "before": "cursor or null",
        "after": "cursor or null",
        "oldest_in_range": "RFC3339",
        "histogram": {"step_seconds": 10, "groups": ["debug", "info", "warn", "error"],
                      "points": [{"t": "…", "counts": [0, 12, 1, 0]}]},
        "warnings": [{"code": "W_RANGE_SHORTENED", "message": "logs is kept for 14 days, so this reads from <date>."}]
      }
      ```
    - IDs map to names from SQLite. A service no longer in SQLite is named `deleted service <id>`, and an unknown server is named `#<id>`.
  - `POST /api/projects/{id}/query/check`:
    - Body: `{query, pos}`. Answers `{error?: {code, message, pos}, completions: [{label, insert, kind: "source"|"name"|"value"}]}`.
    - Completions at `pos`:
      - source names
      - the source's names
      - values for `service`: the project's service names
      - values for `level` and `stream`: their fixed values
  - Errors from ClickHouse:
    - timeout (code 159) or memory (code 241) answer `422`, with the code `E_QUERY_TOO_EXPENSIVE` and the message `This query read too much. Narrow the time range or add a filter.`
    - anything else answers `502`, and is logged without the query's values.

- [ ] **Step 1: Write the tests** (a fake `Select`, except where marked integration).
  - `TestQueryOffIs409`.
  - `TestQuery422HasPosition`.
  - `TestQueryNamesDeletedService`.
  - `TestQueryOtherProjectsServiceIsUnknown`: `service=<a service of another project>` gives `E_UNKNOWN_SERVICE`.
  - `TestCheckCompletesServiceNames`: `logs{service=` gives the project's service names.
  - `TestQueryTooExpensive`: ClickHouse code 159 gives `422 E_QUERY_TOO_EXPENSIVE`.
- [ ] **Step 2: Run** `cd server && go test ./internal/api -run 'Query|Check'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): run MQL queries for a project`

---

### Task 10: Live tails start where history ends

**Files:**
- Modify:
  - `agent/{tailer.go,line.go,tailer_test.go}`
  - `server/internal/live/{viewer.go,agent.go}` and their tests
  - `server/api/openapi.yaml` (the log view's grant gains `since`)

**Interfaces:**
- The `tail` message gains `"since": "<RFC3339Nano>"`, which is optional.
  - When it is set, the follower reads `docker logs --since <since>` instead of `--tail <backlog>`, and skips lines stamped at or before `since`.
  - `since` older than 1 hour is treated as 1 hour ago.
- The viewer's renew passes the page's `since` through, and agents that ignore it fall back to `backlog`.

- [ ] **Step 1: Write the tests.**
  - `TestTailSinceSkipsOlderLines` (agent).
  - `TestTailSinceCappedAtOneHour` (agent).
  - `TestViewerForwardsSince` (server).
- [ ] **Step 2: Run** `cd agent && go test ./...` and `cd server && go test ./internal/live`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: live log tails can start where stored history ends`

---

### Task 11: The explorer

**Files:**
- Create:
  - `web/app/(shell)/projects/[id]/observability/page.tsx`
  - `web/components/observability/{explorer.tsx,query-bar.tsx,time-range.tsx,histogram.tsx,result-table.tsx,row-detail.tsx,url-state.ts,url-state.test.ts,edit-query.ts,edit-query.test.ts}`
- Modify:
  - `web/app/(shell)/projects/[id]/page.tsx`: tabs **Services** and **Observability**
  - `web/lib/api` (regenerated)
- Test: `web/e2e/observability.spec.ts`

**Interfaces:**
- Consumes: Task 9's endpoints.
- Produces:
  - `export function Explorer(props: { projectId: number; fixed?: string; liveDefault?: boolean })`. `fixed` is a filter that is always ANDed, such as `service=7`. Task 12 uses it.
  - `export function editQuery(query: string, op: "=" | "!=", name: string, value: string): string` adds a term inside the source's braces. It creates the braces when there are none, and replaces an existing term on the same name with the same operator.
  - `export function readUrlState(params: URLSearchParams): { query: string; range: Range; tz: string }` and `writeUrlState(...)`. The query, range and time zone live in the URL.
- Layout and copy:
  - The query bar's placeholder is `Write an MQL query, or type anything to search your logs`.
  - The bar has a book icon that links to `/docs/reference/mql`, a time range, a live/pause button, and **Run**. Cmd/Ctrl+Enter also runs.
  - Range presets are 15 min, 1 hour, 6 hours, 24 hours, 7 days and 30 days, plus **Custom**. The default is 15 min.
  - Source chips are **Logs** and **Build Logs**.
  - Suggestions for `logs`: **Only errors** (`logs{level=error}`), **Warnings and errors** (`logs{(level=warn or level=error)}`) and **Only stderr** (`logs{stream=stderr}`). For `build_logs`: **Only errors**.
  - The result panel has a title (**Runtime log lines** or **Build log lines**) and a row count, shown as `100+ rows` when there is an `before` cursor.
  - The histogram has one stacked bar per step, coloured by level, with a legend of the totals, such as `info 631` and `error 3`. Clicking a legend item hides that level.
  - The table's columns are timestamp, service and message. For build logs, the service column shows the deployment.
  - The row detail shows every field, with `=` and `≠` buttons that call `editQuery` and run, and **Copy JSON**.
  - **Load newer** sits at the top, and **Oldest in range <date>** at the end when there is no `before`. Scrolling to the end loads the next page.
  - Live polls every 5 s with `after` and prepends new rows. Scrolling away from the top pauses it, and a button counts the new rows.
  - Warnings show as a line at the bottom of the panel.
  - `409 E_OBSERVABILITY_OFF` shows `Connect ClickHouse in Settings → Observability to search logs.` with a link.

- [ ] **Step 1: Write the tests.**
  - `edit-query.test.ts`:
    - `editQuery("logs", "=", "level", "error")` gives `logs{level=error}`.
    - `editQuery("logs{level=info}", "=", "level", "error")` gives `logs{level=error}`.
    - `editQuery("timeout", "!=", "service", "api")` gives `logs{service!=api} timeout`.
    - A value with a space is quoted.
  - `url-state.test.ts`: a round trip keeps the query, range and time zone.
  - `observability.spec.ts`, with the API mocked:
    - Clicking **Logs** runs `logs`.
    - Clicking `=` on a row's level runs `logs{level=error}`.
    - **Oldest in range** shows on the last page.
- [ ] **Step 2: Run** `cd web && pnpm test observability && pnpm e2e observability`. Expected: FAIL.
- [ ] **Step 3: Implement,** with the existing `ui` components and Tailwind tokens. The histogram is plain SVG.
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): the Observability explorer for logs and build logs`

---

### Task 12: Settings page, Logs tab and deployment logs

**Files:**
- Create:
  - `web/app/(shell)/settings/observability/{page.tsx,form.tsx,actions.ts,actions.test.ts}`
  - `web/components/observability/history-logs.tsx`
- Modify:
  - `web/app/(shell)/settings/layout.tsx` (nav entry)
  - `web/app/(shell)/services/[id]/logs/page.tsx`
  - `web/app/(shell)/deployments/[id]/page.tsx`
  - `web/app/(shell)/servers/[id]/page.tsx` (collection warning)
  - `web/components/logs-viewer.tsx` (accepts `since` and a list of rows shown before the live lines)
- Test: `web/e2e/observability.spec.ts` (extends Task 11's)

**Interfaces:**
- Consumes: Task 2's settings endpoints, Task 9's query, Task 10's `since`, Task 11's `Explorer`.
- **Settings → Observability:**
  - A form for the URL, database, both logins and passwords, and both retentions, with **Save**. Field errors come from `422 errors`.
  - The grant SQL in a code block with copy.
  - A nodes table: server, logs on or off, last batch, dropped in the last hour, error.
  - **Disconnect**, and **Delete stored data**, which asks for the database name to be typed.
  - Off-state copy: `Store logs in your own ClickHouse to search them later. Nothing is stored until you connect one.`
- **The service Logs tab:**
  - With observability on, it renders `HistoryLogs`. It loads the newest 500 rows of `logs{service=<id>}` from the query API, then opens the existing live viewer with `since` set to the newest row's ts.
  - The viewer drops live lines matching a shown row on container, ts and text.
  - Scrolling to the top loads older pages.
  - An **Open in explorer** link goes to the project's Observability tab with the query filled in.
  - With observability off, it is today's viewer with the copy line from Global Constraints.
- **A deployment's page** gains **Runtime logs**: `<Explorer fixed="deployment=<id>" />`, with the source fixed to `logs`. It is hidden when observability is off.
- **A server's page** warns `Logs haven't been stored from this server for 5 minutes.` when `collect_health.logs.on` is true, `last_batch_at` is more than 5 minutes old, and the server has running containers.

- [ ] **Step 1: Write the tests.**
  - `actions.test.ts`: `saveObservability` omits empty password fields, and maps `422 errors` onto fields.
  - `observability.spec.ts`:
    - Saving the form with a mocked `422` shows `errors.nodes_user` under the nodes' login.
    - The Logs tab with history shows stored rows, then a live row, with no repeat of the newest stored row.
- [ ] **Step 2: Run** `cd web && pnpm test settings/observability && pnpm e2e observability`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): connect ClickHouse, and read stored logs on services and deployments`

---

### Task 13: Docs

**Files:**
- Create:
  - `docs/guides/observability.mdx`
  - `docs/reference/mql.mdx`
- Modify:
  - `docs/guides/live-stats-and-logs.mdx` ("Nothing is stored" becomes conditional)
  - `docs/reference/agent-protocol.mdx` (the `collect` answer, the snapshot's `collect`, `since` on `tail`)
  - `docs/docs.json` (nav)
  - `docs/changelog.mdx`

**Interfaces:**
- **`observability.mdx`:**
  - what is stored, and the warning that services' own output may contain secrets
  - creating the database and running the grant SQL
  - the two logins and why the nodes' login can only insert
  - reaching ClickHouse from nodes: a mesh address, or HTTPS
  - retention, and what happens during an outage, including Docker's 30 MB per container
  - the nodes table, disconnecting, and deleting stored data
- **`mql.mdx`:**
  - a quickstart: from `logs` to `logs{service=api level=error} "timeout"`
  - the O1 grammar
  - each source's names
  - every error and warning code from Tasks 8 and 9
  - a line saying rollups, HTTP logs, metrics, traces, DNS and flows come later
- Copy follows the docs' existing voice and table style.

- [ ] **Step 1: Write the pages.**
- [ ] **Step 2: Run** `cd docs && npx mint broken-links`. Expected: no broken links.
- [ ] **Step 3: Commit** `docs: keep and search logs with ClickHouse`

---

### Task 14: End to end on the lab

**Files:**
- Modify: `script/lab-install-e2e.sh`, which gains an observability stage

**Interfaces:**
- Consumes: everything above, and the M1 lab: one control plane and one node, from `lab/install/`.
- The stage:
  1. runs ClickHouse on the control plane box, bound to its mesh address, with `GrantSQL`
  2. connects it through `PUT /api/settings/observability`
  3. deploys an image service that prints `hello <n>` every second to stdout and `oops <n>` to stderr
  4. waits for `logs{service=<id>} hello` to return rows
  5. stops ClickHouse for 30 s and starts it again
  6. checks that every `hello <n>` in that window is stored exactly once
  7. checks that `logs{level=error}` returns the `oops` lines

- [ ] **Step 1: Write the stage.**
- [ ] **Step 2: Run** `script/lab-install-e2e.sh`. Expected: PASS, with the stage's summary showing 0 missing and 0 repeated lines.
- [ ] **Step 3: Commit** `test(lab): stored logs survive a ClickHouse outage end to end`
