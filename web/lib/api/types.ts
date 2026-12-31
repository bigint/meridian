// Made by `meridian types`; do not edit.

export type AcceptLinkRequest = { name: string, password: string, };

export type AttentionItem = { state: DriftState, service_id: string | null, server_id: string | null, count: number, };

export type AuditKind = "deploys" | "services" | "people" | "settings";

export type AuditPage = { rows: Array<AuditRow>, next: string | null, };

export type AuditRow = { id: string, at: string, actor: string, action: string, target_kind: string | null, target_id: string | null, target_name: string | null, project_id: string | null, project_name: string | null, commit_sha: string | null, commit_message: string | null, details: JsonValue, };

export type Board = { cells: Array<BoardCell>, services: Array<NamedRef>, servers: Array<BoardServer>, };

export type BoardCell = { service_id: string, server_id: string, state: DriftState, versions: Array<string>, };

export type BoardPage = { attention?: Array<AttentionItem> | null, getting_started?: GettingStarted | null, cells: Array<BoardCell>, services: Array<NamedRef>, servers: Array<BoardServer>, };

export type BoardServer = { id: string, name: string, short_name: string, labels: StringMap, last_seen_at: string | null, };

export type BuildLog = { log: string, truncated: boolean, deployment: Deployment, log_days: number, };

export type BuildsRequest = { build_concurrency: number, };

export type CertificateState = "waiting_for_dns" | "issuing" | "issued" | "failed";

export type ClickHouseHealth = { ready: boolean, version: string, event_days: number, metrics_days: number, tables: Array<ClickHouseTable>, };

export type ClickHouseTable = { table: string, rows: number, bytes: number, };

export type Created = { id: string, };

export type DNSRecordHint = { type: string, name: string, value: string, };

export type Database = { postgres: PostgresHealth, clickhouse: ClickHouseHealth, };

export type DeployMarker = { at: number, deployment_id: string, };

export type Deployment = { id: string, service_id: string, kind: DeploymentKind, commit_sha: string | null, commit_message: string | null, repo: string | null, branch: string | null, image: string | null, image_available: boolean, status: DeploymentStatus, error: string | null, actor: string | null, actor_email: string | null, created_at: string, started_at: string | null, finished_at: string | null, };

export type DeploymentKind = "push" | "manual" | "rollback" | "redeploy";

export type DeploymentList = { deployments: Array<Deployment>, };

export type DeploymentStatus = "queued" | "building" | "deploying" | "active" | "failed" | "cancelled" | "removed";

export type DomainCertificate = { state: CertificateState, not_after: string | null, last_error: string | null, next_try_at: string | null, };

export type DomainInput = { name: string, };

export type DraftInput = { settings: ServiceSettings, };

export type DriftState = "in_sync" | "missing" | "stray" | "stale" | "unknown";

export type Edge = { address: string | null, nameservers: Array<EdgeNameserver>, records: Array<DNSRecordHint>, };

export type EdgeAddressInput = { address: string, };

export type EdgeNameserver = { name: string, server_id: string, server_name: string, ipv4: string, ipv6: string | null, };

export type EdgeRequest = { edge: boolean, public_ipv4: string | null, public_ipv6: string | null, nameserver: boolean, };

export type EmailChannel = { host: string, port: number, username: string | null, from_address: string, password_set: boolean, };

export type EmailChannelInput = { host: string, port: number, username: string, password: string, from_address: string, };

export type EmailTestSent = { to: string, };

export type FirstRunRequest = { setup_code: string, name: string, email_address: string, password: string, };

export type FirstRunState = { open: boolean, version: string, };

export type GetBoardParams = { project?: string | null, };

export type GetMapParams = { region?: string, provider?: string, role?: string, };

export type GettingStarted = { projects: boolean, reports: boolean, deploys: boolean, };

export type GitHubApp = { name: string, html_url: string, owner: string, install_url: string, };

export type GitHubAppInput = { app_id: string, private_key: string, };

export type GitHubBranchList = { branches: Array<string>, };

export type GitHubInstallation = { account: string, html_url: string, all_repositories: boolean, };

export type GitHubInstallationList = { installations: Array<GitHubInstallation>, };

export type GitHubRepo = { full_name: string, default_branch: string, private: boolean, };

export type GitHubRepoList = { repos: Array<GitHubRepo>, };

export type GitHubStatus = { connected: boolean, app: GitHubApp | null, webhook_url: string, };

export type HeaviestBy = "cpu" | "memory";

export type HeavyContainer = { id: string, service_id: string | null, service: string | null, kind: string, name: string, state: string | null, health: string | null, cpu_cores: number | null, mem_used: number | null, };

export type HistoryLine = { key: string, metric: string, group: string | null, label: string, points: Array<HistoryPoint>, };

export type HistoryPoint = [number, number | null];

export type HistoryRange = "1h" | "6h" | "24h" | "7d" | "30d";

export type HistoryScope = "fleet" | "server" | "project" | "service";

export type HistorySeries = { from: number, to: number, step: number, series: Array<HistoryLine>, deploys: Array<DeployMarker>, warnings: Array<HistoryWarning>, };

export type HistorySeriesParams = { scope: HistoryScope, id?: string | null, metrics: string, range?: HistoryRange, by?: SeriesBy | null, };

export type HistorySummary = { tiles: Array<HistoryTile>, warnings: Array<HistoryWarning>, };

export type HistorySummaryParams = { scope: HistoryScope, id?: string | null, range?: HistoryRange, };

export type HistoryTile = { key: TileKey, value: number | null, previous: number | null, unit: HistoryUnit, };

export type HistoryTop = { rows: Array<HistoryTopRow>, warnings: Array<HistoryWarning>, };

export type HistoryTopParams = { range?: HistoryRange, by: TopBy, limit: number, };

export type HistoryTopRow = { key: string, label?: string, requests: number, p95?: number, };

export type HistoryUnit = "cores" | "percent" | "bytes" | "ms" | "count";

export type HistoryWarning = { code: HistoryWarningCode, message: string, table?: string, days?: number, };

export type HistoryWarningCode = "W_RANGE_SHORTENED" | "W_METRIC_UNAVAILABLE";

export type HubLocation = { location_name: string | null, latitude: number | null, longitude: number | null, };

export type InviteRequest = { email_address: string, role: Role, };

export type InviteRow = { id: string, email_address: string, role: Role, created_by: string | null, expires_at: string, };

export type JoinRole = "builder" | "node";

export type JoinTokenCreated = { command: string, expires_at: string, };

export type JoinTokenInput = { roles: Array<JoinRole>, };

export type JsonValue = number | string | boolean | Array<JsonValue> | { [key in string]: JsonValue } | null;

export type JumpKind = "service" | "server" | "project";

export type JumpResult = { kind: JumpKind, id: string, name: string, };

export type JumpResults = { results: Array<JumpResult>, };

export type LastDeploy = { id: string, service_name: string, status: DeploymentStatus, created_at: string, };

export type LinkInfo = { kind: string, email_address: string, };

export type LinkSent = { url: string, emailed: boolean, email_error: string | null, };

export type ListRecentDeploymentsParams = { status?: string, limit?: number | null, };

export type LiveBatch = { source: string, lines?: Array<LiveLine>, dropped?: number, ended?: boolean, refused?: string, };

export type LiveContainerStats = { id: string, cpu_cores: number, memory_used: number, memory_limit: number, net_rx: number, net_tx: number, };

export type LiveHost = { cores: number, };

export type LiveLine = { t: string, s: "out" | "err", m: string, };

export type LiveStats = { host?: LiveHost, containers: Array<LiveContainerStats>, };

export type LocationRequest = { latitude: number | null, longitude: number | null, };

export type LogContainers = { ids: Array<string>, };

export type LogPlacement = { container_id: string, deployment_id: string | null, name: string, state: string | null, health: string | null, image: string | null, started_at: string | null, running: boolean, server: NamedRef, service: NamedRef | null, };

export type LogShipping = { last_batch_at: string | null, rows_dropped_1h: number, last_error: string | null, };

export type LogSource = { id: string, container_id: string, label: string, server: string, name: string, tone: number, };

export type LogStream = "logs" | "traffic";

export type LogView = { stream: LogStream, grant: string, sources: Array<LogSource>, hidden: number, log_days: number, };

export type MapHub = { lat: number, lng: number, name: string, };

export type MapPath = { site: string, live: boolean, };

export type MapSite = { key: string, lat: number, lng: number, radius: number, name: string, stale: boolean, regions: string, href: string, servers: Array<NamedRef>, };

export type NamedRef = { id: string, name: string, };

export type NotificationKind = "email";

export type NotificationSwitches = { enabled: boolean, deploy_succeeded: boolean, deploy_failed: boolean, domain_problem: boolean, };

export type Notifications = { email: EmailChannel | null, };

export type PlacementLogView = { stream: LogStream, grant: string, sources: Array<LogSource>, targets: StringMap, placement: LogPlacement, };

export type Position = { x: number, y: number, };

export type PostgresHealth = { ready: boolean, version: string, bytes: number | null, };

export type Project = { id: string, name: string, services: Array<ProjectService>, last_deploy?: LastDeploy, };

export type ProjectDetail = { id: string, name: string, created_at: string, services: Array<ServiceSummary>, };

export type ProjectInput = { name: string, };

export type ProjectLayoutInput = { positions: Array<ServicePosition>, };

export type ProjectLinks = { links: Array<ServiceLink>, };

export type ProjectList = { projects: Array<Project>, };

export type ProjectNotifications = { switches: NotificationSwitches, email_set: boolean, };

export type ProjectService = { id: string, name: string, source: ServiceSource, status: DeploymentStatus | null, };

export type QueryBucket = { t: number, counts: { [key in string]: number }, };

export type QueryError = { code: QueryErrorCode, message: string, };

export type QueryErrorCode = "E_RANGE" | "E_PAGE" | "E_LIMIT";

export type QueryHistogram = { step: number, buckets: Array<QueryBucket>, };

export type QueryLevel = "debug" | "info" | "warn" | "error";

export type QueryRequest = { source: QuerySource, service?: string, server?: string, deployment?: string, replica?: string, levels?: Array<QueryLevel>, stream?: QueryStream, status?: Array<QueryStatus>, search?: string, from: number, to: number, before?: string, limit?: number, histogram?: boolean, };

export type QueryResult = { source: QuerySource, rows: Array<{ [key in string]: JsonValue }>, before?: string, oldest?: number, from: number, to: number, histogram: QueryHistogram, warnings: Array<HistoryWarning>, };

export type QuerySource = "logs" | "http";

export type QueryStatus = "2xx" | "3xx" | "4xx" | "5xx";

export type QueryStream = "stdout" | "stderr";

export type RecentDeployment = { id: string, kind: DeploymentKind, commit_sha: string | null, commit_message: string | null, image: string | null, status: DeploymentStatus, error: string | null, actor: string | null, actor_email: string | null, created_at: string, started_at: string | null, finished_at: string | null, service: NamedRef, project: NamedRef, };

export type RecentDeploymentList = { deployments: Array<RecentDeployment>, };

export type RegionInfo = { code: string, city: string, country: string, live_servers: number, };

export type RegionRequest = { region: string, };

export type RegistryCredentials = { username: string, password: string, };

export type RegistrySignIn = { registry: string, username: string, };

export type RestartPolicy = "no" | "on-failure" | "always";

export type RetentionInput = { event_days: number, metrics_days: number, };

export type Role = "viewer" | "member" | "admin" | "owner";

export type RoleRequest = { role: Role, };

export type SeriesBy = "service" | "server" | "replica" | "status_class";

export type ServerBoard = { cells: Array<BoardCell>, services: Array<NamedRef>, };

export type ServerDetail = { edge: boolean, public_ipv4: string | null, public_ipv6: string | null, nameserver: boolean, build_concurrency: number, board: ServerBoard, private_address: string | null, private_name: string | null, subnet: string | null, log_shipping: LogShipping | null, roles: Array<string>, running: number, stray: number, id: string, name: string, short_name: string, hostname: string, labels: StringMap, latitude: number | null, longitude: number | null, agent_version: string | null, last_seen_at: string | null, reporting: boolean, stale: boolean, live_node: boolean, region: string | null, disk_used: number | null, disk_free: number | null, };

export type ServerHeaviest = { rows: Array<HeavyContainer>, warnings: Array<HistoryWarning>, };

export type ServerHeaviestParams = { range?: HistoryRange, by: HeaviestBy, };

export type ServerList = { servers: Array<ServerSummary>, };

export type ServerSummary = { roles: Array<string>, running: number, stray: number, id: string, name: string, short_name: string, hostname: string, labels: StringMap, latitude: number | null, longitude: number | null, agent_version: string | null, last_seen_at: string | null, reporting: boolean, stale: boolean, live_node: boolean, region: string | null, disk_used: number | null, disk_free: number | null, };

export type ServiceDetail = { id: string, name: string, project: NamedRef, variables_count: number, settings: ServiceSettings, draft: ServiceSettings | null, pending_changes: number, variables_changed: boolean, active: Deployment | null, auto_deploy_paused: boolean, domains: Array<string>, registry: RegistrySignIn | null, node_ids: Array<string>, draft_node_ids: Array<string> | null, nodes: Array<NamedRef>, volume: VolumeDetail | null, };

export type ServiceDomain = { name: string, certificate: DomainCertificate | null, records: Array<DNSRecordHint>, anchors: Array<DNSRecordHint>, };

export type ServiceInput = { name: string, source: ServiceSource, port?: number | null, registry?: RegistryCredentials | null, };

export type ServiceLink = { from: string, to: string, };

export type ServiceNodesInput = { node_ids: Array<string>, };

export type ServicePosition = { service_id: string, x: number, y: number, };

export type ServiceProjectInput = { project_id: string, };

export type ServiceRestart = { policy: RestartPolicy, max_retries: number, };

export type ServiceSettings = { source: ServiceSource, build_command?: string, start_command?: string, port: number, health_path?: string, health_timeout: number, restart: ServiceRestart, auto_deploy: boolean, volume?: ServiceVolume, memory_mib: number, cpu_millicores: number, watch_paths?: Array<string>, };

export type ServiceSource = { kind: SourceKind, repo?: string, branch?: string, root_dir?: string, dockerfile_path?: string, image?: string, };

export type ServiceSummary = { id: string, name: string, source: ServiceSource, status: DeploymentStatus | null, domain: string | null, volume: VolumeSummary | null, position: Position | null, staged: number, };

export type ServiceVolume = { path: string, id: string, };

export type SessionInfo = { user: User, version: string, };

export type Settings = { location: HubLocation, };

export type SignInRequest = { email_address: string, password: string, };

export type SourceKind = "repo" | "image";

export type StringMap = { [key in string]: string };

export type TileKey = "requests" | "error_rate" | "p95" | "cpu" | "memory" | "egress";

export type TopBy = "service" | "country" | "status";

export type TrafficView = { stream: LogStream, grant: string, sources: Array<LogSource>, proxy_servers: number, };

export type User = { name: string | null, email_address: string, display_name: string, role: Role, };

export type UserList = { users: Array<UserRow>, invites: Array<InviteRow>, };

export type UserRow = { id: string, name: string | null, email_address: string, display_name: string, role: Role, last_seen_at: string | null, is_you: boolean, };

export type UserSettingsRequest = { name: string, email_address: string, password: string, current_password?: string, };

export type Variables = { vars: StringMap, version: string, };

export type VolumeDetail = { path: string, node: NamedRef | null, used_bytes: number | null, measured_at: string | null, };

export type VolumeInput = { path: string, node_id?: string, };

export type VolumeSummary = { path: string, used_bytes: number | null, };

export type WorldMap = { hub: MapHub | null, sites: Array<MapSite>, flows: Array<MapPath>, unlocated: Array<string>, label_values: { [key in string]: Array<string> }, };
