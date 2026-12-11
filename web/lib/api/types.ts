// Made by `meridian types`; do not edit.

export type AttentionItem = { state: DriftState, service_id: string | null, server_id: string | null, count: number, };

export type Board = { cells: Array<BoardCell>, services: Array<BoardService>, servers: Array<BoardServer>, };

export type BoardCell = { service_id: string, server_id: string, state: DriftState, versions: Array<string>, };

export type BoardPage = { 
/**
 * Only with no project.
 */
attention?: Array<AttentionItem> | null, 
/**
 * Only with no project.
 */
getting_started?: GettingStarted | null, cells: Array<BoardCell>, services: Array<BoardService>, servers: Array<BoardServer>, };

export type BoardServer = { id: string, name: string, short_name: string, labels: StringMap, last_seen_at: string | null, };

export type BoardService = { id: string, name: string, };

export type BuildLog = { log: string, 
/**
 * The log lost its start to the 1 MiB kept: log is the end of it.
 */
truncated: boolean, deployment: Deployment, 
/**
 * How many days ClickHouse keeps logs.
 */
log_days: number, };

export type BuildsRequest = { 
/**
 * 1 or more.
 */
build_concurrency: number, };

export type ClickHouseHealth = { ready: boolean, version: string, event_days: number, metrics_days: number, tables: Array<ClickHouseTable>, };

export type ClickHouseTable = { table: string, rows: number, bytes: number, };

export type Cloudflare = { token_set: boolean, 
/**
 * How it is doing, in a few words; null while the token isn't set.
 */
status: string | null, tone: Tone | null, problems: Array<string>, 
/**
 * The fleet's one tunnel, whose connectors run on edges spread over regions, plus any older per-region tunnel until no record points at it.
 */
tunnels: Array<CloudflareTunnel>, 
/**
 * By name, with their DNS records as Meridian last made them.
 */
domains: Array<CloudflareDomain>, };

export type CloudflareDomain = { name: string, service_id: string, service_name: string, project_id: string, project_name: string, 
/**
 * ok, pending, problem (see dns_error), outside (no zone the token sees), or null while Cloudflare isn't connected.
 */
dns: DnsState | null, dns_error: string | null, 
/**
 * The <id>.cfargotunnel.com of the tunnel its record points at; null until the pass chose one.
 */
target: string | null, };

export type CloudflareRemoved = { left: Array<string>, };

export type CloudflareToken = { value: string, };

export type CloudflareTunnel = { region: string, 
/**
 * The name Meridian gave it at Cloudflare.
 */
name: string, 
/**
 * Such as inactive, healthy, degraded or down; null until checked.
 */
status: string | null, 
/**
 * How many connections the edges' connectors hold open.
 */
connections: number, 
/**
 * Why the last check or make failed.
 */
error: string | null, checked_at: string | null, };

export type Created = { id: string, };

export type Database = { postgres: PostgresHealth, clickhouse: ClickHouseHealth, };

export type DeleteHistoryInput = { confirm: string, };

export type DeployMarker = { 
/**
 * Unix seconds
 */
at: number, deployment_id: string, };

export type Deployment = { id: string, service_id: string, kind: DeploymentKind, 
/**
 * Null for an image deployment.
 */
commit_sha: string | null, 
/**
 * That commit's message's first line.
 */
commit_message: string | null, 
/**
 * `owner/name`; null for an image deployment.
 */
repo: string | null, 
/**
 * Null for an image deployment.
 */
branch: string | null, 
/**
 * Null until a build pushes one.
 */
image: string | null, 
/**
 * It has one, and its builder's registry hasn't given it up.
 */
image_available: boolean, status: DeploymentStatus, error: string | null, 
/**
 * Who asked for it; null for Meridian itself
 */
actor: string | null, 
/**
 * For their picture; null for Meridian itself
 */
actor_email: string | null, created_at: string, started_at: string | null, finished_at: string | null, };

export type DeploymentKind = "push" | "manual" | "rollback" | "redeploy";

export type DeploymentList = { deployments: Array<Deployment>, };

export type DeploymentStatus = "queued" | "building" | "deploying" | "active" | "failed" | "cancelled" | "removed";

export type DnsState = "ok" | "pending" | "problem" | "outside";

export type DomainInput = { 
/**
 * Such as shop.example.com.
 */
name: string, };

export type DraftInput = { settings: ServiceSettings, };

export type DriftState = "in_sync" | "missing" | "stray" | "stale" | "unknown";

export type EdgeRequest = { edge: boolean, };

export type FirstRunRequest = { setup_code: string, name: string, email_address: string, password: string, };

export type FirstRunState = { open: boolean, 
/**
 * The server's version, such as 0.9.2, or dev.
 */
version: string, };

export type GetBoardParams = { project?: string | null, };

export type GetMapParams = { region?: string, provider?: string, role?: string, };

export type GettingStarted = { projects: boolean, reports: boolean, deploys: boolean, };

export type GitHubApp = { name: string, 
/**
 * Its page on GitHub.
 */
html_url: string, 
/**
 * The account that owns it.
 */
owner: string, 
/**
 * Where an account installs it, picking repositories.
 */
install_url: string, };

export type GitHubAppInput = { 
/**
 * The App ID on the App's page on GitHub.
 */
app_id: string, 
/**
 * The private key GitHub made for the App, as its .pem file holds it.
 */
private_key: string, };

export type GitHubBranchList = { branches: Array<string>, };

export type GitHubInstallation = { 
/**
 * The user or organization.
 */
account: string, 
/**
 * Its settings page on GitHub, where repositories are picked.
 */
html_url: string, 
/**
 * Whether it reaches every repository of the account, not picked ones.
 */
all_repositories: boolean, };

export type GitHubInstallationList = { installations: Array<GitHubInstallation>, };

export type GitHubRepo = { full_name: string, default_branch: string, private: boolean, };

export type GitHubRepoList = { repos: Array<GitHubRepo>, };

export type GitHubStatus = { 
/**
 * Whether Meridian has a GitHub App whose key it can open.
 */
connected: boolean, 
/**
 * The App; null until one is made.
 */
app: GitHubApp | null, 
/**
 * `MERIDIAN_URL`'s `/hooks/github`.
 */
webhook_url: string, };

export type HeaviestBy = "cpu" | "memory";

export type HeavyContainer = { 
/**
 * Cores busy, averaged over the range; null when it wasn't measured then.
 */
cpu_cores: number | null, 
/**
 * Bytes, averaged over the range; null when it wasn't measured then.
 */
mem_used: number | null, container_id: string, 
/**
 * From the meridian.deployment label; null when the container has none.
 */
deployment_id: string | null, id: string, service_id: string | null, name: string, 
/**
 * A service's container (app), or one of Meridian's own.
 */
kind: string, 
/**
 * The service name its labels give.
 */
service: string | null, image: string | null, version: string | null, state: string | null, health: string | null, started_at: string | null, };

export type HistoryError = { code: HistoryErrorCode, message: string, };

export type HistoryErrorCode = "E_HISTORY_UNAVAILABLE" | "E_PARAM";

export type HistoryLine = { 
/**
 * The metric, or metric:group with by
 */
key: string, metric: string, 
/**
 * The group's key with by; "other" for the rest past the top 10
 */
group: string | null, label: string, points: Array<HistoryPoint>, };

export type HistoryPoint = [number, number | null];

export type HistoryRange = "1h" | "6h" | "24h" | "7d" | "30d";

export type HistoryScope = "fleet" | "server" | "project" | "service";

export type HistorySeries = { 
/**
 * Unix seconds
 */
from: number, 
/**
 * Unix seconds
 */
to: number, 
/**
 * Seconds
 */
step: number, series: Array<HistoryLine>, deploys: Array<DeployMarker>, warnings: Array<HistoryWarning>, };

export type HistorySeriesParams = { scope: HistoryScope, 
/**
 * The server, project or service; not for fleet.
 */
id?: string | null, 
/**
 * Comma list: cpu, cpu_percent, memory, memory_percent, network_rx, network_tx, disk_read, disk_write, load1, disk_used, requests, errors_4xx, errors_5xx, error_rate, p50, p95, p99, egress
 */
metrics: string, range?: HistoryRange, by?: SeriesBy | null, };

export type HistorySummary = { from: number, to: number, tiles: Array<HistoryTile>, warnings: Array<HistoryWarning>, };

export type HistorySummaryParams = { scope: HistoryScope, 
/**
 * The server, project or service; not for fleet.
 */
id?: string | null, range?: HistoryRange, };

export type HistoryTile = { key: TileKey, value: number | null, 
/**
 * Null where the range before is older than retention keeps
 */
previous: number | null, unit: HistoryUnit, };

export type HistoryTop = { rows: Array<HistoryTopRow>, warnings: Array<HistoryWarning>, };

export type HistoryTopParams = { range?: HistoryRange, by: TopBy, limit?: number | null, };

export type HistoryTopRow = { key: string, 
/**
 * The service's name; only by service
 */
label?: string, requests: number, 
/**
 * Milliseconds; only by status
 */
p95?: number, };

export type HistoryUnit = "cores" | "percent" | "bytes" | "ms" | "count";

export type HistoryWarning = { code: HistoryWarningCode, 
/**
 * Such as "http is kept for 14 days"
 */
message: string, table?: string, days?: number, };

export type HistoryWarningCode = "W_RANGE_SHORTENED" | "W_METRIC_UNAVAILABLE";

export type HubLocation = { location_name: string | null, latitude: number | null, longitude: number | null, };

export type HubLocationRequest = { location_name: string | null, latitude: number | null, longitude: number | null, };

export type JoinRole = "builder" | "node";

export type JoinTokenCreated = { command: string, expires_at: string, };

export type JoinTokenInput = { roles: Array<JoinRole>, };

export type JsonValue = number | string | boolean | Array<JsonValue> | { [key in string]: JsonValue } | null;

export type JumpKind = "service" | "server" | "project";

export type JumpParams = { q?: string, };

export type JumpResult = { kind: JumpKind, id: string, name: string, };

export type JumpResults = { results: Array<JumpResult>, };

export type LastDeploy = { id: string, service_name: string, status: DeploymentStatus, created_at: string, };

export type ListRecentDeploymentsParams = { 
/**
 * Comma list of statuses
 */
status?: string, limit?: number | null, };

export type LiveBatch = { 
/**
 * The placement's id
 */
source: string, lines?: Array<LiveLine>, 
/**
 * Lines the agent dropped since the last batch
 */
dropped?: number, 
/**
 * The container stopped
 */
ended?: boolean, 
/**
 * Why the agent won't tail it
 */
refused?: string, };

export type LiveContainerStats = { 
/**
 * Cores busy
 */
cpu_cores?: number, 
/**
 * The container's full id
 */
id: string, 
/**
 * Bytes
 */
memory_limit?: number, 
/**
 * Bytes
 */
memory_used?: number, net_rx?: number, net_tx?: number, };

export type LiveHost = { 
/**
 * Cores busy
 */
cpu_cores?: number, 
/**
 * Cores the host has
 */
cores?: number, 
/**
 * Bytes
 */
disk_total?: number, 
/**
 * Bytes
 */
disk_used?: number, load1?: number, 
/**
 * Bytes
 */
memory_total?: number, 
/**
 * Bytes
 */
memory_used?: number, };

export type LiveLine = { 
/**
 * Docker's RFC 3339 timestamp, as Docker wrote it
 */
t: string, s: "out" | "err", m: string, };

export type LiveStats = { containers: Array<LiveContainerStats>, 
/**
 * Left out until the agent has two samples of the host to compare
 */
host?: LiveHost, };

export type LocationRequest = { latitude: number | null, longitude: number | null, };

export type LogBatch = { lines?: Array<LiveLine>, 
/**
 * Lines the agent dropped since the last batch
 */
dropped?: number, 
/**
 * The container stopped
 */
ended?: boolean, 
/**
 * Why the agent won't tail it
 */
refused?: string, };

export type LogContainers = { 
/**
 * In the view's order.
 */
ids: Array<string>, };

export type LogPlacement = { id: string, container_id: string, 
/**
 * From the meridian.deployment label; null when the container has none.
 */
deployment_id: string | null, name: string, state: string | null, health: string | null, image: string | null, started_at: string | null, running: boolean, server: NamedRef, service: NamedRef | null, };

export type LogShipping = { last_batch_at: string | null, rows_dropped_1h: number, last_error: string | null, };

export type LogSource = { id: string, 
/**
 * As its agent reported it; stored log rows keep its first 12 characters as replica.
 */
container_id: string, label: string, server: string, 
/**
 * Such as `web`; the container's own name when it runs no service.
 */
name: string, tone: number, };

export type LogStream = "logs" | "traffic";

export type LogView = { stream: LogStream, grant: string, sources: Array<LogSource>, 
/**
 * Containers past the most one page reads at once.
 */
hidden: number, 
/**
 * How many days ClickHouse keeps logs.
 */
log_days: number, };

export type MapHub = { lat: number, lng: number, name: string, };

export type MapPath = { 
/**
 * The site's key.
 */
site: string, live: boolean, };

export type MapSite = { key: string, lat: number, lng: number, radius: number, name: string, 
/**
 * No server there is reporting fresh.
 */
stale: boolean, regions: string, href: string, 
/**
 * Its servers, by id.
 */
servers: Array<NamedRef>, };

export type NamedRef = { id: string, name: string, };

export type PlacementInfo = { container_id: string, 
/**
 * From the meridian.deployment label; null when the container has none.
 */
deployment_id: string | null, id: string, service_id: string | null, name: string, 
/**
 * A service's container (app), or one of Meridian's own.
 */
kind: string, 
/**
 * The service name its labels give.
 */
service: string | null, image: string | null, version: string | null, state: string | null, health: string | null, started_at: string | null, };

export type PlacementLogView = { stream: LogStream, grant: string, sources: Array<LogSource>, 
/**
 * Keyed by the 12-character container id the proxy's request lines carry.
 */
targets: StringMap, placement: LogPlacement, };

export type PostgresHealth = { ready: boolean, version: string, bytes: number | null, };

export type Project = { id: string, name: string, services_count: number, 
/**
 * Of any service and status; absent when none.
 */
last_deploy?: LastDeploy, };

export type ProjectDetail = { id: string, name: string, created_at: string, services: Array<ServiceSummary>, };

export type ProjectInput = { name: string, };

export type ProjectLinks = { links: Array<ServiceLink>, };

export type ProjectList = { projects: Array<Project>, };

export type ProjectUpdate = { name?: string, };

export type QueryBucket = { 
/**
 * The step's start, Unix seconds
 */
t: number, 
/**
 * Rows by level or by status class (2xx)
 */
counts: { [key in string]: number }, };

export type QueryError = { code: QueryErrorCode, message: string, };

export type QueryErrorCode = "E_RANGE" | "E_PAGE" | "E_LIMIT";

export type QueryHistogram = { 
/**
 * Seconds
 */
step: number, buckets: Array<QueryBucket>, };

export type QueryLevel = "debug" | "info" | "warn" | "error";

export type QueryRequest = { source: QuerySource, service?: string, 
/**
 * logs and http only
 */
server?: string, deployment?: string, 
/**
 * logs and http only: the start of a container id
 */
replica?: string, 
/**
 * logs: any of these levels; every level when empty or left out
 */
levels?: Array<QueryLevel>, stream?: QueryStream, 
/**
 * http only: any of these classes; every status when empty or left out
 */
status?: Array<QueryStatus>, 
/**
 * Text the message (logs) or path (http) holds, any case
 */
search?: string, 
/**
 * Unix seconds
 */
from: number, 
/**
 * Unix seconds; rows before it
 */
to: number, 
/**
 * A cursor from an earlier page: the rows older than it
 */
before?: string, 
/**
 * Rows a page; 100 when left out
 */
limit?: number, 
/**
 * Count the histogram; true when left out. False returns only its step.
 */
histogram?: boolean, };

export type QueryResult = { source: QuerySource, 
/**
 * Newest first: id (its cursor), ts, service, service_id and deployment, plus the source's own columns.
 */
rows: Array<{ [key in string]: JsonValue }>, 
/**
 * The cursor for older rows; absent when this page reaches the start of the range
 */
before?: string, 
/**
 * Unix seconds: the range's start, when this page reaches it
 */
oldest?: number, 
/**
 * Unix seconds; later than asked when the range was shortened
 */
from: number, 
/**
 * Unix seconds
 */
to: number, histogram: QueryHistogram, warnings: Array<HistoryWarning>, };

export type QuerySource = "logs" | "http";

export type QueryStatus = "2xx" | "3xx" | "4xx" | "5xx";

export type QueryStream = "stdout" | "stderr";

export type RecentDeployment = { id: string, kind: DeploymentKind, 
/**
 * Null for an image deployment.
 */
commit_sha: string | null, 
/**
 * That commit's message's first line.
 */
commit_message: string | null, 
/**
 * Null until a build pushes one.
 */
image: string | null, status: DeploymentStatus, error: string | null, 
/**
 * Who asked for it; null for Meridian itself
 */
actor: string | null, 
/**
 * For their picture; null for Meridian itself
 */
actor_email: string | null, created_at: string, started_at: string | null, finished_at: string | null, service: NamedRef, project: NamedRef, };

export type RecentDeploymentList = { deployments: Array<RecentDeployment>, };

export type RegionInfo = { code: string, name: string, city: string, 
/**
 * The ISO country code.
 */
country: string, 
/**
 * Servers in it that are alive: a server silent 5 minutes is not.
 */
live_servers: number, };

export type RegionRequest = { region: string, };

export type RegistryCredentials = { username: string, 
/**
 * Or a token, such as a GitHub token that can read packages for GHCR.
 */
password: string, };

export type RegistrySignIn = { 
/**
 * Its host, and port, in lower case; Docker Hub is `docker.io`.
 */
registry: string, username: string, };

export type RestartPolicy = "no" | "on-failure" | "always";

export type RetentionInput = { event_days: number, metrics_days: number, };

export type SeriesBy = "service" | "server" | "replica" | "status_class";

export type ServerBoard = { cells: Array<BoardCell>, services: Array<BoardService>, };

export type ServerDetail = { board: ServerBoard, 
/**
 * Null for a server that runs alone.
 */
private_address: string | null, 
/**
 * Such as 10.0.8.0/22 on a node; null otherwise.
 */
subnet: string | null, 
/**
 * Log shipping to history, as its agent last reported; null before.
 */
log_shipping: LogShipping | null, 
/**
 * Any of control, builder and node.
 */
roles: Array<string>, 
/**
 * How many containers run on it, as its agent last reported.
 */
running: number, 
/**
 * Services Meridian didn't place there (stray board cells); 0 while it isn't reporting.
 */
stray: number, id: string, name: string, short_name: string, hostname: string, labels: StringMap, latitude: number | null, longitude: number | null, agent_version: string | null, interval_seconds: number | null, last_seen_at: string | null, reporting: boolean, stale: boolean, 
/**
 * A node, not deleted: services' copies are placed on these, by region.
 */
live_node: boolean, 
/**
 * Takes public traffic: runs the world tunnel's connector when the connector limit allows, and gets the public routes.
 */
edge: boolean, 
/**
 * How many builds it runs at once, when a builder.
 */
build_concurrency: number, 
/**
 * A code from the region list; null until one is set.
 */
region: string | null, };

export type ServerHeaviest = { rows: Array<HeavyContainer>, warnings: Array<HistoryWarning>, };

export type ServerHeaviestParams = { range?: HistoryRange, by: HeaviestBy, };

export type ServerList = { servers: Array<ServerSummary>, };

export type ServerSummary = { 
/**
 * Any of control, builder and node.
 */
roles: Array<string>, 
/**
 * How many containers run on it, as its agent last reported.
 */
running: number, 
/**
 * Services Meridian didn't place there (stray board cells); 0 while it isn't reporting.
 */
stray: number, id: string, name: string, short_name: string, hostname: string, labels: StringMap, latitude: number | null, longitude: number | null, agent_version: string | null, interval_seconds: number | null, last_seen_at: string | null, reporting: boolean, stale: boolean, 
/**
 * A node, not deleted: services' copies are placed on these, by region.
 */
live_node: boolean, 
/**
 * Takes public traffic: runs the world tunnel's connector when the connector limit allows, and gets the public routes.
 */
edge: boolean, 
/**
 * How many builds it runs at once, when a builder.
 */
build_concurrency: number, 
/**
 * A code from the region list; null until one is set.
 */
region: string | null, };

export type ServiceDetail = { id: string, name: string, project: NamedRef, 
/**
 * How many variables it has. Their values are never part of this answer.
 */
variables_count: number, settings: ServiceSettings, draft: ServiceSettings | null, 
/**
 * Draft settings changed, plus one for staged regions, plus one for changed variables.
 */
pending_changes: number, 
/**
 * Variables changed since the newest deployment; counts as a pending change.
 */
variables_changed: boolean, active: Deployment | null, auto_deploy_paused: boolean, 
/**
 * In the order they were added.
 */
domains: Array<string>, 
/**
 * The credentials its image is pulled with from a private registry.
 */
registry: RegistrySignIn | null, 
/**
 * The regions it runs in, and its copies in each; one copy in one region is picked on the
 * first deploy, none before then.
 */
regions: Array<Want>, 
/**
 * Take over `regions` on the next apply; null when none are staged.
 */
draft_regions: Array<Want> | null, 
/**
 * Each of its regions with fewer servers than its copies, said in a line.
 */
short: Array<string>, 
/**
 * Live nodes its current deployment runs on; with a volume only the first.
 */
nodes: Array<NamedRef>, volume: VolumeDetail | null, };

export type ServiceInput = { name: string, source: ServiceSource, 
/**
 * Meridian sets PORT to it; 8080 when left out.
 */
port?: number | null, 
/**
 * For an image from a private registry, what it takes to pull it.
 */
registry?: RegistryCredentials | null, };

export type ServiceLink = { 
/**
 * The service whose variables name the other.
 */
from: string, 
/**
 * The service they name.
 */
to: string, };

export type ServiceRegionsInput = { 
/**
 * Regions with live servers: at least one copy, and only one for a service with a volume.
 */
regions: Array<Want>, };

export type ServiceRestart = { policy: RestartPolicy, max_retries: number, };

export type ServiceSettings = { source: ServiceSource, build_command?: string, start_command?: string, port: number, 
/**
 * Path a new container must answer 2xx or 3xx at before it takes traffic; none waits for its port.
 */
health_path?: string, 
/**
 * Seconds a new container has to pass its health check: 1 to 600.
 */
health_timeout: number, restart: ServiceRestart, auto_deploy: boolean, 
/**
 * Absolute mount path of the service's volume; with one it runs on one node.
 */
volume_path?: string, 
/**
 * The volume's own id, new on every attach; the Docker volume is named after it.
 */
volume_id?: string, 
/**
 * Memory limit per container, in MiB; 0 for none.
 */
memory_mib: number, 
/**
 * CPU limit per container, in thousandths of a core; 0 for none.
 */
cpu_millicores: number, 
/**
 * Gitignore-style patterns a push must change to deploy, `!` to exclude; empty is the whole root directory.
 */
watch_paths?: Array<string>, };

export type ServiceSource = { kind: SourceKind, 
/**
 * `owner/name`.
 */
repo?: string, branch?: string, 
/**
 * The directory to build in; none is the repository root.
 */
root_dir?: string, 
/**
 * Relative to `root_dir`; none uses its `Dockerfile` if there is one, else Railpack.
 */
dockerfile_path?: string, 
/**
 * A full image reference with a tag or a digest.
 */
image?: string, };

export type ServiceSummary = { id: string, name: string, source: ServiceSource, 
/**
 * The newest deployment's status; null before the first
 */
status: DeploymentStatus | null, 
/**
 * The first domain added.
 */
domain: string | null, 
/**
 * Its volume, if it has one; with one it runs on one node.
 */
volume: VolumeSummary | null, };

export type SessionInfo = { user: User, version: string, };

export type Settings = { location: HubLocation, };

export type SignInRequest = { email_address: string, password: string, };

export type SourceKind = "repo" | "image";

export type StringMap = { [key in string]: string };

export type TileKey = "requests" | "error_rate" | "p95" | "cpu" | "memory" | "egress";

export type Tone = "ok" | "warn" | "bad";

export type TopBy = "service" | "country" | "status";

export type TrafficView = { stream: LogStream, grant: string, sources: Array<LogSource>, proxy_servers: number, };

export type User = { name: string | null, email_address: string, display_name: string, };

export type UserSettingsRequest = { name: string, email_address: string, password: string, 
/**
 * The password now: checked when the email address or the password changes.
 */
current_password?: string, };

export type Variables = { vars: StringMap, };

export type VolumeDetail = { 
/**
 * Absolute mount path.
 */
path: string, 
/**
 * The node that holds its data; null before the first deploy.
 */
node: NamedRef | null, 
/**
 * What it holds, as last measured; null before the first measurement.
 */
used_bytes: number | null, measured_at: string | null, };

export type VolumeInput = { 
/**
 * Absolute mount path.
 */
path: string, 
/**
 * The region that keeps it, for a service that runs more than one copy.
 */
region?: string, };

export type VolumeSummary = { 
/**
 * Absolute mount path.
 */
path: string, 
/**
 * What it holds, as last measured; null before the first measurement.
 */
used_bytes: number | null, };

export type Want = { region: string, count: number, };

export type WorldMap = { hub: MapHub | null, sites: Array<MapSite>, flows: Array<MapPath>, unlocated: Array<string>, 
/**
 * For the label filters.
 */
label_values: { [key in string]: Array<string> }, filters: StringMap, };
