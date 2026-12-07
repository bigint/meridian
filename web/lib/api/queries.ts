import { keepPreviousData, queryOptions } from "@tanstack/react-query";
import { nearestCloudflareLocation } from "../cloudflare-locations";
import { api, data } from "./client";
import type { components, paths } from "./schema";

type QueryOf<P extends keyof paths> = paths[P] extends {
  get: { parameters: { query?: infer Q } };
}
  ? NonNullable<Q>
  : never;

type BoardQuery = QueryOf<"/api/board">;
type MapQuery = QueryOf<"/api/map">;
type HistorySeriesQuery = QueryOf<"/api/history/series">;
type HistorySummaryQuery = QueryOf<"/api/history/summary">;
type HistoryTopQuery = QueryOf<"/api/history/top">;
type RecentDeploymentsQuery = QueryOf<"/api/deployments">;
type QueryRequest = components["schemas"]["QueryRequest"];
export type QueryFilters = Omit<
  QueryRequest,
  "from" | "to" | "before" | "after" | "limit" | "histogram"
>;
export type QueryResult = components["schemas"]["QueryResult"];
type LogView = components["schemas"]["LogView"];
type WorldMap = components["schemas"]["WorldMap"];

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

const path = (id: string) => ({ params: { path: { id } } });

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
      queryFn: () => data(api.GET("/api/session"))
    }),
  // A miss isn't retried: the next key asks anew.
  jump: (q: string) =>
    queryOptions({
      queryKey: ["jump", q],
      queryFn: () => data(api.GET("/api/jump", { params: { query: { q } } })),
      retry: false,
      staleTime: 30_000
    }),
  firstRun: () =>
    queryOptions({
      queryKey: ["setup"],
      queryFn: () => data(api.GET("/api/setup")),
      staleTime: 0
    }),
  board: (query: BoardQuery) =>
    queryOptions({
      queryKey: ["board", query],
      placeholderData: keepPreviousData,
      queryFn: () => data(api.GET("/api/board", { params: { query } }))
    }),
  map: (query: MapQuery) =>
    queryOptions({
      queryKey: ["map", query],
      placeholderData: keepPreviousData,
      queryFn: () =>
        data(api.GET("/api/map", { params: { query } })).then(namePlaces)
    }),
  projects: () =>
    queryOptions({
      queryKey: ["projects"],
      queryFn: () => data(api.GET("/api/projects"))
    }),
  project: (id: string) =>
    queryOptions({
      queryKey: ["projects", id],
      queryFn: () => data(api.GET("/api/projects/{id}", path(id)))
    }),
  projectLinks: (id: string) =>
    queryOptions({
      queryKey: ["projects", id, "links"],
      queryFn: () => data(api.GET("/api/projects/{id}/links", path(id)))
    }),
  service: (id: string) =>
    queryOptions({
      queryKey: ["services", id],
      queryFn: () => data(api.GET("/api/services/{id}", path(id)))
    }),
  deployments: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "deployments"],
      queryFn: () =>
        data(api.GET("/api/services/{id}/deployments", path(serviceId)))
    }),
  // Each read decrypts every value, so live refresh skips it.
  variables: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "variables"],
      queryFn: () =>
        data(api.GET("/api/services/{id}/variables", path(serviceId))),
      meta: { history: true }
    }),
  serviceLogs: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "logs"],
      queryFn: () => data(api.GET("/api/services/{id}/logs", path(serviceId))),
      ...stream
    }),
  // No grant, so live refresh keeps it current.
  serviceLogContainers: (serviceId: string) =>
    queryOptions({
      queryKey: ["services", serviceId, "log-containers"],
      queryFn: () =>
        data(
          api.GET("/api/services/{id}/logs/containers", path(serviceId))
        ).then((r) => r.ids)
    }),
  placementLogs: (id: string) =>
    queryOptions({
      queryKey: ["placements", id, "logs"],
      queryFn: () => data(api.GET("/api/placements/{id}/logs", path(id))),
      ...stream
    }),
  projectLogs: (id: string) =>
    queryOptions({
      queryKey: ["projects", id, "logs"],
      queryFn: () => data(api.GET("/api/projects/{id}/logs", path(id))),
      ...stream
    }),
  projectLogContainers: (id: string) =>
    queryOptions({
      queryKey: ["projects", id, "log-containers"],
      queryFn: () =>
        data(api.GET("/api/projects/{id}/logs/containers", path(id))).then(
          (r) => r.ids
        )
    }),
  // No read says which proxies run, so poll every 5 s until one reports.
  traffic: () =>
    queryOptions({
      queryKey: ["traffic"],
      queryFn: () => data(api.GET("/api/traffic")),
      ...stream,
      refetchInterval: (query: { state: { data?: LogView } }) =>
        query.state.data?.sources.length === 0 ? 5_000 : false
    }),
  buildLog: (deploymentId: string) =>
    queryOptions({
      queryKey: ["deployments", deploymentId, "build-log"],
      queryFn: () =>
        data(api.GET("/api/deployments/{id}/build-log", path(deploymentId)))
    }),
  servers: () =>
    queryOptions({
      queryKey: ["servers"],
      queryFn: () => data(api.GET("/api/servers"))
    }),
  server: (id: string) =>
    queryOptions({
      queryKey: ["servers", id],
      queryFn: () => data(api.GET("/api/servers/{id}", path(id)))
    }),
  settings: () =>
    queryOptions({
      queryKey: ["settings"],
      queryFn: () => data(api.GET("/api/settings"))
    }),
  github: () =>
    queryOptions({
      queryKey: ["github"],
      queryFn: () => data(api.GET("/api/github"))
    }),
  cloudflare: () =>
    queryOptions({
      queryKey: ["cloudflare"],
      queryFn: () => data(api.GET("/api/cloudflare"))
    }),
  // Its refusal is shown, not retried.
  githubInstallations: () =>
    queryOptions({
      queryKey: ["github", "installations"],
      queryFn: () => data(api.GET("/api/github/installations")),
      retry: false
    }),
  // GitHub's refusal is shown, not retried.
  githubRepos: () =>
    queryOptions({
      queryKey: ["github", "repos"],
      queryFn: () => data(api.GET("/api/github/repos")),
      retry: false
    }),
  // The default branch is offered anyway, so a failure only shortens the list.
  branches: (repo: string) =>
    queryOptions({
      queryKey: ["github", "branches", repo],
      queryFn: async () => {
        const [owner = "", name = ""] = repo.split("/");
        const { branches } = await data(
          api.GET("/api/github/repos/{owner}/{repo}/branches", {
            params: { path: { owner, repo: name } }
          })
        );
        return branches;
      },
      enabled: /^[^/]+\/[^/]+$/.test(repo),
      retry: false
    }),
  historySeries: (query: HistorySeriesQuery) =>
    queryOptions({
      queryKey: ["history", "series", query],
      placeholderData: keepPreviousData,
      queryFn: () =>
        data(api.GET("/api/history/series", { params: { query } })),
      ...polled
    }),
  historySummary: (query: HistorySummaryQuery) =>
    queryOptions({
      queryKey: ["history", "summary", query],
      placeholderData: keepPreviousData,
      queryFn: () =>
        data(api.GET("/api/history/summary", { params: { query } })),
      ...polled
    }),
  historyTop: (query: HistoryTopQuery) =>
    queryOptions({
      queryKey: ["history", "top", query],
      placeholderData: keepPreviousData,
      queryFn: () => data(api.GET("/api/history/top", { params: { query } })),
      ...polled
    }),
  // The table stats cost ClickHouse queries, so it polls every 15 s instead of live refresh.
  database: () =>
    queryOptions({
      queryKey: ["database"],
      queryFn: () => data(api.GET("/api/database")),
      meta: { history: true },
      refetchInterval: 15_000
    }),
  recentDeployments: (query: RecentDeploymentsQuery) =>
    queryOptions({
      queryKey: ["deployments", query],
      placeholderData: keepPreviousData,
      queryFn: () => data(api.GET("/api/deployments", { params: { query } }))
    }),
  // Never retried; 422 and 503 bodies stay in the ApiError.
  runQuery: (projectId: string | null, body: QueryRequest) =>
    queryOptions({
      queryKey: ["history", "query", projectId, body],
      placeholderData: keepPreviousData,
      queryFn: () =>
        data(
          projectId === null
            ? api.POST("/api/query", { body })
            : api.POST("/api/projects/{id}/query", { ...path(projectId), body })
        ),
      ...history
    })
};
