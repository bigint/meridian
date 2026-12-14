import {
  infiniteQueryOptions,
  keepPreviousData,
  queryOptions
} from "@tanstack/react-query";
import { nearestCloudflareLocation } from "../cloudflare-locations";
import { get, post } from "./client";
import type {
  AuditKind,
  AuditPage,
  BoardPage,
  BuildLog,
  Cloudflare,
  Database,
  DeploymentList,
  FirstRunState,
  GetBoardParams,
  GetMapParams,
  GitHubBranchList,
  GitHubInstallationList,
  GitHubRepoList,
  GitHubStatus,
  HistorySeries,
  HistorySeriesParams,
  HistorySummary,
  HistorySummaryParams,
  HistoryTop,
  HistoryTopParams,
  JumpResults,
  LinkInfo,
  ListRecentDeploymentsParams,
  LogContainers,
  LogView,
  Notifications,
  PlacementLogView,
  ProjectDetail,
  ProjectLinks,
  ProjectList,
  ProjectNotifications,
  QueryRequest,
  QueryResult,
  RecentDeploymentList,
  RegionInfo,
  ServerDetail,
  ServerHeaviest,
  ServerHeaviestParams,
  ServerList,
  ServiceDetail,
  SessionInfo,
  Settings,
  TrafficView,
  UserList,
  Variables,
  WorldMap
} from "./types";

export type { QueryResult };

export type QueryFilters = Omit<
  QueryRequest,
  "from" | "to" | "before" | "limit" | "histogram"
>;

// A place with no city or region label is named after the nearest city.
const namePlaces = (map: WorldMap): WorldMap => ({
  ...map,
  sites: map.sites.map((site) =>
    site.name
      ? site
      : {
          ...site,
          name:
            nearestCloudflareLocation(site.lat, site.lng, Infinity)?.city ?? ""
        }
  )
});

// Refetching restarts the viewer with an empty book, so it is read once per page open and live refresh skips it.
const stream = {
  staleTime: Infinity,
  gcTime: 0,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  meta: { stream: true }
} as const;

// Never retried, so a 503 shows at once; live refresh skips it since each costs ClickHouse queries.
const history = {
  retry: false,
  staleTime: 30_000,
  meta: { history: true }
} as const;
const polled = { ...history, refetchInterval: 60_000 } as const;

// Keys start with their subject so a change can drop everything under it.
export const queries = {
  session: () =>
    queryOptions({
      queryKey: ["session"],
      queryFn: () => get<SessionInfo>("/api/session")
    }),
  // A miss isn't retried: the next key asks anew.
  jump: (q: string) =>
    queryOptions({
      queryKey: ["jump", q],
      queryFn: () => get<JumpResults>("/api/jump", { q }),
      retry: false,
      staleTime: 30_000
    }),
  firstRun: () =>
    queryOptions({
      queryKey: ["setup"],
      queryFn: () => get<FirstRunState>("/api/setup"),
      staleTime: 0
    }),
  board: (query: GetBoardParams) =>
    queryOptions({
      queryKey: ["board", query],
      placeholderData: keepPreviousData,
      queryFn: () => get<BoardPage>("/api/board", query)
    }),
  map: (query: GetMapParams) =>
    queryOptions({
      queryKey: ["map", query],
      placeholderData: keepPreviousData,
      queryFn: () => get<WorldMap>("/api/map", query).then(namePlaces)
    }),
  projects: () =>
    queryOptions({
      queryKey: ["projects"],
      queryFn: () => get<ProjectList>("/api/projects")
    }),
  project: (id: string) =>
    queryOptions({
      queryKey: ["projects", id],
      queryFn: () => get<ProjectDetail>(`/api/projects/${id}`)
    }),
  projectLinks: (id: string) =>
    queryOptions({
      queryKey: ["projects", id, "links"],
      queryFn: () => get<ProjectLinks>(`/api/projects/${id}/links`)
    }),
  projectNotifications: (id: string) =>
    queryOptions({
      queryKey: ["projects", id, "notifications"],
      queryFn: () =>
        get<ProjectNotifications>(`/api/projects/${id}/notifications`)
    }),
  service: (id: string) =>
    queryOptions({
      queryKey: ["services", id],
      queryFn: () => get<ServiceDetail>(`/api/services/${id}`)
    }),
  deployments: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "deployments"],
      queryFn: () =>
        get<DeploymentList>(`/api/services/${serviceId}/deployments`)
    }),
  // Each read decrypts every value, so live refresh skips it.
  variables: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "variables"],
      queryFn: () => get<Variables>(`/api/services/${serviceId}/variables`),
      meta: { history: true }
    }),
  serviceLogs: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "logs"],
      queryFn: () => get<LogView>(`/api/services/${serviceId}/logs`),
      ...stream
    }),
  // No grant, so live refresh keeps it current.
  serviceLogContainers: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "log-containers"],
      queryFn: () =>
        get<LogContainers>(`/api/services/${serviceId}/logs/containers`).then(
          (r) => r.ids
        )
    }),
  placementLogs: (id: string) =>
    queryOptions({
      queryKey: ["placements", id, "logs"],
      queryFn: () => get<PlacementLogView>(`/api/placements/${id}/logs`),
      ...stream
    }),
  // No read says which proxies run, so poll every 5 s until one reports.
  traffic: () =>
    queryOptions({
      queryKey: ["traffic"],
      queryFn: () => get<TrafficView>("/api/traffic"),
      ...stream,
      refetchInterval: (query: { state: { data?: TrafficView } }) =>
        query.state.data?.sources.length === 0 ? 5_000 : false
    }),
  buildLog: (deploymentId: string) =>
    queryOptions({
      queryKey: ["deployments", deploymentId, "build-log"],
      queryFn: () => get<BuildLog>(`/api/deployments/${deploymentId}/build-log`)
    }),
  regions: () =>
    queryOptions({
      queryKey: ["regions"],
      queryFn: () => get<RegionInfo[]>("/api/regions")
    }),
  servers: () =>
    queryOptions({
      queryKey: ["servers"],
      queryFn: () => get<ServerList>("/api/servers")
    }),
  server: (id: string) =>
    queryOptions({
      queryKey: ["servers", id],
      queryFn: () => get<ServerDetail>(`/api/servers/${id}`)
    }),
  serverHeaviest: (id: string, query: ServerHeaviestParams) =>
    queryOptions({
      queryKey: ["servers", id, "heaviest", query],
      placeholderData: keepPreviousData,
      queryFn: () => get<ServerHeaviest>(`/api/servers/${id}/heaviest`, query),
      ...polled
    }),
  settings: () =>
    queryOptions({
      queryKey: ["settings"],
      queryFn: () => get<Settings>("/api/settings")
    }),
  github: () =>
    queryOptions({
      queryKey: ["github"],
      queryFn: () => get<GitHubStatus>("/api/github")
    }),
  cloudflare: () =>
    queryOptions({
      queryKey: ["cloudflare"],
      queryFn: () => get<Cloudflare>("/api/cloudflare")
    }),
  notifications: () =>
    queryOptions({
      queryKey: ["notifications"],
      queryFn: () => get<Notifications>("/api/notifications")
    }),
  // Its refusal is shown, not retried.
  githubInstallations: () =>
    queryOptions({
      queryKey: ["github", "installations"],
      queryFn: () => get<GitHubInstallationList>("/api/github/installations"),
      retry: false
    }),
  // GitHub's refusal is shown, not retried.
  githubRepos: () =>
    queryOptions({
      queryKey: ["github", "repos"],
      queryFn: () => get<GitHubRepoList>("/api/github/repos"),
      retry: false
    }),
  // The default branch is offered anyway, so a failure only shortens the list.
  branches: (repo: string) =>
    queryOptions({
      queryKey: ["github", "branches", repo],
      queryFn: async () => {
        const [owner = "", name = ""] = repo.split("/");
        const { branches } = await get<GitHubBranchList>(
          `/api/github/repos/${encodeURIComponent(owner)}/${encodeURIComponent(name)}/branches`
        );
        return branches;
      },
      enabled: /^[^/]+\/[^/]+$/.test(repo),
      retry: false
    }),
  historySeries: (query: HistorySeriesParams) =>
    queryOptions({
      queryKey: ["history", "series", query],
      placeholderData: keepPreviousData,
      queryFn: () => get<HistorySeries>("/api/history/series", query),
      ...polled
    }),
  historySummary: (query: HistorySummaryParams) =>
    queryOptions({
      queryKey: ["history", "summary", query],
      placeholderData: keepPreviousData,
      queryFn: () => get<HistorySummary>("/api/history/summary", query),
      ...polled
    }),
  historyTop: (query: HistoryTopParams) =>
    queryOptions({
      queryKey: ["history", "top", query],
      placeholderData: keepPreviousData,
      queryFn: () => get<HistoryTop>("/api/history/top", query),
      ...polled
    }),
  // The table stats cost ClickHouse queries, so it polls every 15 s instead of live refresh.
  database: () =>
    queryOptions({
      queryKey: ["database"],
      queryFn: () => get<Database>("/api/database"),
      meta: { history: true },
      refetchInterval: 15_000
    }),
  recentDeployments: (query: ListRecentDeploymentsParams) =>
    queryOptions({
      queryKey: ["deployments", query],
      placeholderData: keepPreviousData,
      queryFn: () => get<RecentDeploymentList>("/api/deployments", query)
    }),
  // Never retried; 422 and 503 bodies stay in the ApiError.
  runQuery: (projectId: string | null, body: QueryRequest) =>
    queryOptions({
      queryKey: ["history", "query", projectId, body],
      placeholderData: keepPreviousData,
      queryFn: () =>
        post<QueryResult>(
          projectId === null
            ? "/api/query"
            : `/api/projects/${projectId}/query`,
          body
        ),
      ...history
    }),
  users: () =>
    queryOptions({
      queryKey: ["users"],
      queryFn: () => get<UserList>("/api/users")
    }),
  // A used, expired or unknown link is a 404, shown as it is, not retried.
  link: (token: string) =>
    queryOptions({
      queryKey: ["links", token],
      queryFn: () => get<LinkInfo>(`/api/links/${encodeURIComponent(token)}`),
      retry: false,
      staleTime: Infinity
    }),
  audit: (user: string, project: string, kind: AuditKind | "") =>
    infiniteQueryOptions({
      queryKey: ["audit", user, project, kind],
      initialPageParam: "",
      queryFn: ({ pageParam }) =>
        get<AuditPage>("/api/audit", {
          user: user || undefined,
          project: project || undefined,
          kind: kind || undefined,
          before: pageParam || undefined
        }),
      getNextPageParam: (page) => page.next ?? undefined
    })
};
