# Observability in ClickHouse

Status: draft for the operator's review, 2026-12-03. Builds on [Meridian as a self-hosted Railway](2026-12-03-self-hosted-railway-design.md). The operator chose full parity with Railway's Observability page: logs, build logs, HTTP logs, metrics, traces, DNS and network flows, a query language and dashboards.

## Why

Meridian's logs, stats and traffic are live only. The agent streams them while a page holds a lease, and Meridian keeps nothing ([Live stats and logs](../../docs/guides/live-stats-and-logs.mdx), [Traffic](../../docs/guides/traffic.mdx)). If a service crashed at 3 a.m., the lines that explain it are gone. Nobody can ask "which endpoint got slow since Tuesday's deploy?"

Railway answers this with one **Observability** page per project. It has a query bar, a time range, chips for each kind of data, and results as a histogram, a table and a row detail. Saved queries become dashboards. Meridian should do the same on the team's own ClickHouse. When no ClickHouse is connected, Meridian behaves as it does today: live only, nothing stored.

## Goals

- Connecting a ClickHouse database in **Settings → Observability** makes every node send what it sees to ClickHouse: runtime logs, HTTP requests through Torii, metrics, trace spans, DNS lookups and network flows. Build logs are stored too.
- A project's **Observability** tab has one query bar over all of it. Typing words searches the logs. Picking a chip (**Metrics, Logs, Build Logs, HTTP Logs, DNS, Network Flows, Spans, Traces**) starts a query for that source. Queries return either rows or time series.
- Results look the same for every source:
  - a histogram over the range, with a legend that counts each group
  - a table, with **Load newer** at the top and **Oldest in range** at the bottom
  - a row detail pane with **Copy JSON**, and `=` / `≠` / `by` on each field
- A live toggle follows new rows as they arrive.
- **Add to dashboard** saves a query as a block. Each project has a dashboard, with **Start with a simple dashboard** to begin.
- A service's **Logs** tab and a deployment's page use the same views, filtered to that service or deployment.
- The query language is the same everywhere: the explorer, dashboards and the API. A future assistant or MCP server can use it unchanged.
- Without ClickHouse, nothing changes, and the Observability tab says what connecting one gives you.

## Non-goals

- Running ClickHouse for the operator. They bring their own, which can be a ClickHouse Cloud service or an image service on Meridian. A one-click ClickHouse template can come with the database templates.
- A clustered or replicated ClickHouse. The schema uses plain `MergeTree`, which can move to `ReplicatedMergeTree` later.
- Alerts and notifications on queries.
- An AI assistant in the page. Railway has one. Meridian exposes the query API so one can be added.
- Logs of Meridian, the agents, Kaji or the builder. Torii's request lines are the one exception, as HTTP events.
- Redacting secrets that a service prints.
- Per-service retention, or turning collection off for one service.
- Sampling traces. Every span a service sends is kept, up to the limits below.

## Anti-goals

- **Collected data going through the control plane.** One noisy service must not slow Meridian down. Nodes write to ClickHouse directly. Build logs are the exception: Meridian already receives them.
- **A full-rights ClickHouse login on every node.** Nodes can only insert.
- **Browsers or query text reaching ClickHouse as SQL.** Meridian compiles every query itself into parameterized SQL, with limits.
- **Collection turned on by accident.** Nothing is stored until an operator connects ClickHouse. The settings page lists what will be stored.
- **A query that can hurt ClickHouse.** Every query has a time range and caps on time, memory, rows and series.

## Approaches

### Getting data into ClickHouse

1. **The agent on each node ships everything it sees straight to ClickHouse (chosen).** It already reads container logs, Torii's request log and container stats. It gains a shipper, an OTLP receiver for spans, and readers for DNS and flows. It uses an insert-only login Meridian gives it.
2. **Nodes send to Meridian, which writes to ClickHouse.** Simpler credentials, but every event crosses the control plane. Set aside (anti-goal 1).
3. **A collector on every node: Vector, the OpenTelemetry Collector or Fluent Bit.** Mature, but it's another process for the installer to set up and upgrade, configured outside the UI. Set aside. The OTLP wire format is still used for spans, so services instrument with standard SDKs.

### Querying

1. **Our own small query language, compiled to ClickHouse SQL (chosen).** A source, a filter in braces, an optional rollup with `by`, and stages after `|`. It has the shape of PromQL selectors, which many people know, and covers events and series in one syntax. Costs: a parser, a compiler and docs.
2. **Raw ClickHouse SQL in the query bar.** The most power and no parser to write. But users would need to learn the schema, and it can't be made safe for a shared install without a SQL parser anyway. Set aside.
3. **Filters and dropdowns only, no language.** Easy to use, but dashboards, rollups and arithmetic need a saved form anyway, and that form becomes a language. Set aside. The UI still builds queries with clicks: chips, suggestions, and `=` / `≠` / `by`.

## Decisions

Decisions marked *(designer's call)* were not put to the operator. Check them while reading.

### Turning it on

1. **One install-wide setting in Settings → Observability, stored in the database.** Fields:
   - ClickHouse URL (the HTTP interface)
   - database
   - **Meridian's login**: creates and alters tables, reads every table, and inserts into `build_logs`
   - **nodes' login**: inserts into `logs`, `http`, `metrics`, `spans`, `dns` and `flows` only
   - **event retention** in days (default 14, from 1 to 365)
   - **metrics retention** in days (default 90)

   Passwords are sealed with `MERIDIAN_SECRETS_KEY`. The page shows the SQL that creates both logins with exactly those grants. *(designer's call)*
2. **A plain `http://` URL is allowed only for a mesh address** (`10.210.0.0/16`). Any other URL must be `https://`.
3. **Saving tests both logins before anything is stored.** A login with fewer rights than it needs, or more, is refused with the reason. A nodes' login that can `SELECT` is refused.
4. **Meridian owns the schema.** It creates and migrates the tables on save and on each start, and records the schema version in `meridian_schema`.
5. **Turning it off** stops collection within one agent report. Stored data stays until retention removes it. **Delete stored data** truncates every table after a typed confirmation.
6. **Retention per source.** These keep the event retention: `logs`, `build_logs`, `http`, `spans` and `traces`. `metrics` keeps the metrics retention, with raw 10-second samples kept 7 days and 1-minute rollups for the rest. `dns` and `flows` keep the event retention, at most 7 days. A query that starts before the oldest data is shortened, and the page says so: "`http` is kept for 14 days, so this reads from …". *(designer's call)*

### Shared shape of every event

7. **Every row carries IDs, not names**: `project_id`, `service_id`, `deployment_id`, `server_id` and `replica`. `replica` is the container's 12-character ID. Renaming a service doesn't split its history. Meridian maps IDs to names when it shows and filters them, so `service=api` works. The UI shows a replica as `<server> · <id>`, such as `web-1 · 1913dbd7`.
8. **These IDs come from container labels.** The structured node contract labels each container with its project, service and deployment. The agent knows its server ID from its claimed token. Events from containers without these labels are dropped, except Torii's.
9. **Attributes.** A log line that is a JSON object has its top-level fields flattened into `attributes Map(LowCardinality(String), String)`. Nested keys are joined with dots, with at most 64 keys and 1 KiB per value. Spans keep their OTLP attributes the same way. Queries reach attributes as `@name`. *(designer's call: `Map` over ClickHouse's `JSON` type, for predictable storage)*
10. **Level** is normalized to `debug`, `info`, `warn` or `error`, in this order:
    1. a JSON line's `level`, `severity` or `lvl` field
    2. a leading `DEBUG`, `INFO`, `WARN`/`WARNING` or `ERROR`/`FATAL`/`PANIC` word
    3. otherwise `info` for stdout and `error` for stderr

    *(designer's call)*

### Tables

11. **One table per source**, each `PARTITION BY toDate(ts)` with a `TTL` from decision 6, ordered for the queries the UI makes:

    | Table | Order by | Columns beyond the shared IDs |
    | --- | --- | --- |
    | `logs` | `(project_id, service_id, ts)` | `stream`, `level`, `message`, `attributes`, and a `tokenbf_v1` index on `message` |
    | `build_logs` | `(project_id, service_id, ts)` | `level`, `message` |
    | `http` | `(project_id, service_id, ts)` | `method`, `host`, `path`, `query`, `http_status`, `total_duration` and `upstream_duration` (µs), `rx_bytes`, `tx_bytes`, `src_ip`, `client_ua`, `proto`, `scheme`, `upstream`, `upstream_error`, `request_id`, `trace_id`, `country` |
    | `metrics` | `(project_id, name, service_id, ts)` | `name`, `value Float64`, `volume` |
    | `metrics_1m` | the same | a materialized view of `metrics` with min, max, sum and count per minute |
    | `spans` | `(project_id, service_id, ts)` and a bloom index on `trace_id` | `trace_id`, `span_id`, `parent_span_id`, `name`, `kind`, `component`, `status`, `duration` (µs), `attributes` |
    | `dns` | `(project_id, service_id, ts)` | `qname`, `qtype`, `rcode`, `zone`, `status`, `duration` |
    | `flows` | `(project_id, service_id, ts)` | `protocol`, `direction`, `src_addr`, `dst_addr`, `dst_port`, `peer_kind`, `peer`, `state`, `bytes`, `packets`, `dropped`, `drop_cause` |

    Server-wide metrics, such as host CPU, have `project_id = 0`. `traces` is not a table: the compiler groups `spans` by `trace_id`. *(designer's call: computing traces at query time, kept fast by the bloom index and the range limit)*
12. **Every insert carries an `insert_deduplication_token`**, and each table sets `non_replicated_deduplication_window = 1000`, so a retried batch is stored once.

### Collection on a node

13. **The agent gets its settings from Meridian** in the answer to its snapshot report: URL, database, the nodes' login and an on/off flag. A change takes effect by the next report. Collection also needs the agent's `MERIDIAN_LOGS` on, which the installer sets.
14. **One shipper per node batches every source.** For each table, it sends a batch at 1 second, 1 MiB or 10,000 rows, whichever comes first, as one gzipped `INSERT … FORMAT JSONEachRow` over HTTP. When ClickHouse is down it backs off, up to 1 minute.
    - Sources read from Docker's log files (runtime logs, Torii, DNS) resume from a saved position in `/var/lib/meridian-agent/ship.json`. Docker's log files, capped by Kaji at 3 × 10 MB per container, are their buffer.
    - Sources made in memory (metrics, spans, flows) use a 32 MiB buffer per node, dropping the oldest when full.

    Every drop is counted, and written to `logs` as a `notice` row. *(designer's call)*
15. **Runtime logs.** Every Kaji-managed container on the node is followed continuously. This is separate from the live tailer, which keeps its 20-container cap and its leases. A stopped container is followed until its last line is shipped, before Kaji prunes it. The cap is 1 MiB a second per container, averaged over 10 seconds. Lines are cut at 8 KiB.
16. **HTTP logs come from Torii.** The agent reads Torii's container log, where each line is already one request in JSON ([accesslog.go](../../torii/internal/accesslog/accesslog.go)). It maps the line's `service` and `target` to Meridian IDs. Torii gains three fields:
    - `upstream_duration`, time spent waiting on the service
    - `request_id`
    - `trace_id`

    `country` comes from Cloudflare's `CF-IPCountry` header when present. Lines Torii writes about itself are skipped.
17. **Metrics.** While collection is on, the agent samples every container and the host every 10 seconds. This is separate from the once-a-second live stats, which stay as they are. Built-in metrics:
    - `meridian.cpu.time` (counter, seconds) and `meridian.cpu.limit` (cores)
    - `meridian.memory.usage` and `meridian.memory.limit` (bytes)
    - `meridian.network.rx` and `meridian.network.tx` (counters, bytes)
    - `meridian.disk.read` and `meridian.disk.write` (counters, bytes)
    - `meridian.volume.usage` and `meridian.volume.size` (bytes)
    - `meridian.host.cpu`, `meridian.host.memory`, `meridian.host.load1` and `meridian.host.disk`, with `project_id = 0`

    *(designer's call: names and the 10 s step)*
18. **Spans over OTLP.** The agent runs an OTLP/HTTP receiver (protobuf and JSON) on `:4318` at the node's container network gateway (`10.211.<n>.1`). While collection is on, Meridian sets `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_SERVICE_NAME` and `OTEL_RESOURCE_ATTRIBUTES` on every service. The agent works out a span's service, deployment and replica from the container that sent it, matched by source IP, and never trusts the span's own resource attributes for those. It accepts at most 5,000 spans a second per container. The agent gains a dependency for this, the OTLP protobuf types, the first beyond Go's standard library. *(designer's call)*
19. **Torii starts every trace at the edge.** For each request, Torii continues the trace from an incoming `traceparent`, or starts one. It forwards `traceparent` to the service and writes an edge span (`component = edge`, `kind = server`) to its log. The agent ships it to `spans`. A service that doesn't trace still gets one-span traces of its requests.
20. **DNS** comes from `kaji node`'s private DNS server ([milestone 2](2026-12-03-self-hosted-railway-design.md#milestones)). It writes one JSON line per query to its log, with the asking container's address. The agent reads that log and maps the address to a replica.
21. **Network flows** come from the host's connection tracking, read by the agent. Each flow is a 10-second summary of bytes and packets for one connection. `peer_kind` is one of:
    - `service`: another replica, recognized by its container address
    - `mesh`: another server
    - `internet`
    - `dns`

    The method is left to the builder, with one warning from the lab: Kiri's conntrack netlink socket hit `ENOBUFS` under load. Prefer polling over events, or size the socket buffer and count overruns. *(designer's call)*
22. **Build logs.** When Meridian appends to a deployment's build log in SQLite, it also inserts the lines into `build_logs` in batches, with levels from decision 10. SQLite keeps its 1 MiB tail for the deployment page, which works without ClickHouse.
23. **Each node reports collection health** in its snapshot, per source: on or off, the last accepted batch, rows dropped in the last hour, and the last error. Settings → Observability lists every node with this. A server's page warns when a source on it hasn't shipped for 5 minutes while it has containers running.

### Query language

24. **Its name is MQL for now.** *(designer's call; the operator may prefer a name in the style of Kaji and Torii)* Grammar:

    ```
    query    := expr ( arith expr )*                       -- series arithmetic, such as a / b * 100
    expr     := source filter? search? rollup? ( "|" stage )*
    source   := "logs" | "build_logs" | "http" | "spans" | "traces" | "dns" | "flows"
              | "metric" NAME
    filter   := "{" term* "}"                               -- terms side by side must all match
    term     := name op value | "not" term | "(" term ( "or" term )* ")"
    name     := label | field | "@" attribute
    op       := "=" | "!=" | "=~" | "!~" | ">" | ">=" | "<" | "<="
    value    := word | "quoted" | number unit?              -- 2s, 150ms, 1MB, 5xx
    search   := "quoted text" | words                       -- matches message text
    rollup   := "rollup" agg ( "," agg )* ( "by" name ( "," name )* )?
    agg      := "count" | "sum(" f ")" | "avg(" f ")" | "min(" f ")" | "max(" f ")"
              | "p50(" f ")" | "p90(" f ")" | "p95(" f ")" | "p99(" f ")"
              | "histogram(" f ")" | "count_distinct(" name ")" | "last(" f ")"
    stage    := "rate" | "delta" | "top" N | "bottom" N | "step" duration
              | "fill" ( "zero" | "previous" ) | "window" duration agg
    ```

    - Words with no source search `logs`.
    - A source alone returns rows. `rollup` turns rows into series, one per `by` group, in steps chosen from the range: about 120 points, unless `step` sets them.
    - A metric is always a series. `rate` on a counter gives per-second values.
    - `service` takes a name or ID. `deployment` and `replica` take IDs or their short forms.
    - Each source's labels and fields are listed in the docs and offered as completions.
25. **The compiler turns a query into one parameterized ClickHouse query**, scoped to the project and the time range. User values only ever appear as parameters. Queries over more than 6 hours of `metrics` read `metrics_1m`.
26. **Limits:**
    - 15 seconds and 1 GiB of memory per query
    - 1,000 rows per page
    - 100 series per result
    - 10 sources in one query

    Exceeding a limit returns an error that names the limit and how to narrow the query. Errors and warnings have stable codes, such as `E_TOO_MANY_SERIES` and `W_RANGE_SHORTENED`, so the UI and API can explain them.
27. **API:**
    - `POST /api/projects/{id}/query` takes `{query, from, to, cursor?}` and returns either rows, with columns and a cursor, or series, with labels and points.
    - `POST /api/projects/{id}/query/check` parses a query and returns completions and errors, for the query bar.

    The live toggle reuses the agents' live line for logs and HTTP. For other sources, it reruns the query every 5 seconds for the newest rows.

### Explorer

28. **The Observability tab of a project**, following Railway's layout:
    - the query bar, with syntax highlighting, completions, and a book icon that opens the MQL docs
    - the time range, with presets from 15 minutes to 30 days, a custom range, and a time zone
    - a live/pause toggle, and **Run** (or Cmd/Ctrl+Enter)
    - source chips under the bar, and a row of suggestions for the current source, such as **Only errors**, **Lines per service**, **Lines by level**, **Only 5xx**, **p95 latency** and **Error rate**. Each suggestion is a query written into the bar.
    - the result panel: a title from the source, the row or trace count, the histogram with its legend, the table, and the row detail
    - in the row detail, `=` / `≠` / `by` add `name=value`, `name!=value` or `by name` to the query and run it
    - **Load newer** at the top of a table and **Oldest in range** at the end
    - **Traces** results have a **Traces / Rows** switch. A trace opens a **Waterfall** of its spans and a **Map** of the servers it crossed, placed with the board's server locations. The client is shown at the edge server that received the request, as its own location isn't recorded.
    - the URL holds the query and the range, so any view can be shared as a link
29. **Visualizations** follow the result: rows show as a table, and series as a line chart by default. Each result can switch between line, stacked area, bar, number (the last value or the total), and table.
30. **A service's Logs tab** is the explorer fixed to `logs{service=<id>}`, live on by default. Its look stays close to today's logs viewer: container chips, streams, wrap. A deployment's page shows build and runtime logs fixed to that deployment. The **Traffic** pages gain history the same way, from `http`.

### Dashboards

31. **Each project has one dashboard**, above the explorer on its Observability tab, as on Railway. A block is a saved query with:
    - a title
    - a visualization
    - its own range, or the page's range
    - a size on a 12-column grid

    Blocks can be added from **Add block** or from **Add to dashboard** on any result. They can be dragged, resized, edited and removed.
32. **Start with a simple dashboard** adds these blocks:
    - CPU and memory by service
    - requests per second by service
    - p95 latency by service
    - 5xx rate
    - error log lines by service
33. **Dashboards live in SQLite** (`dashboards`, `dashboard_blocks`), as part of the record. Activity records who added, changed or removed a block.

### Without ClickHouse

34. **Nothing changes for live views.** Live logs, live stats and live traffic work as today, and the Logs tab adds the line "Only live lines. Connect ClickHouse in Settings → Observability to keep history." The Observability tab shows what connecting ClickHouse gives, and a link to the setting. Meridian sets no `OTEL_*` variables, and Torii still forwards a `traceparent` it receives.

### Docs

35. **Guides and reference to add or change:**
    - The logs guide's "Nothing is stored" becomes conditional on ClickHouse.
    - A new guide, *Observability*, covers the setting, logins, retention, what is stored, and that services' own output may contain secrets.
    - A new MQL reference, with a quickstart, the language reference, data sources with each source's labels and fields, a cookbook, and errors and limits.
    - A tracing guide covers the `OTEL_*` variables and Torii's edge spans.
    - The agent protocol reference gets the collection settings, and `since` on tail messages.

## Milestones

Each gets its own plan. O1 needs [platform milestone 1](2026-12-03-self-hosted-railway-design.md#milestones), for container labels and the agent on every node. O5's DNS needs platform milestone 2. Otherwise the O milestones don't depend on milestones 2 or 3.

1. **O1: Storage, logs and the explorer.**
   - the setting, the logins, the schema and retention
   - the shipper, with runtime logs, levels and attributes, and build logs
   - MQL rows only: sources, filters and search
   - the query API, and the explorer with chips, histogram, table, row detail, live, Load newer and Oldest in range
   - the Logs tab and deployment logs on the explorer
2. **O2: HTTP logs and metrics.**
   - Torii's new fields, HTTP logs and Traffic history
   - 10-second metrics and `metrics_1m`
   - MQL rollups, stages and arithmetic
   - series charts and visualizations
3. **O3: Dashboards.** Blocks, the grid, **Add to dashboard** and **Start with a simple dashboard**.
4. **O4: Traces.** The OTLP receiver, the `OTEL_*` variables, Torii's edge spans and `traceparent`, `spans` and `traces`, and the waterfall and map.
5. **O5: DNS and network flows.**

## What's left to the builder

- The Go shape of the shipper, and how it shares Docker log reading with the live tailer.
- Exact column types and codecs. Measure the token and bloom indexes on real data, and change or drop them if a 7-day search of one busy service takes more than a few seconds.
- How the parser reports errors and offers completions.
- How flows are read, per decision 21's warning.
- The dashboard grid component, and the chart library within the existing Tailwind design.

## Known limits

- **One ClickHouse for the install**, with one event retention and one metrics retention.
- **Lines can be lost:**
  - Logs and HTTP lines are lost if ClickHouse is down longer than a container's Docker logs last (30 MB).
  - Metrics, spans and flows are lost once the 32 MiB node buffer fills.
- **A line can be stored twice.** An agent that crashes after a batch is accepted, but before it saves its position, sends those lines again in a new batch.
- **Nodes hold an insert-only credential.** A compromised node can insert false data for any project, but read none.
- **Services' own output is stored as printed**, secrets included.
- **`traces` reads `spans` at query time.** Wide ranges of `traces` are slower than other sources.
- **There are no projects or roles within an install.** Everyone signed in can query every project's data.
