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
// What rows to read, apart from the range and the page.
export type QueryFilters = Omit<
  QueryRequest,
  "from" | "to" | "before" | "after" | "limit" | "histogram"
>;
export type QueryResult = components["schemas"]["QueryResult"];
type LogView = components["schemas"]["LogView"];
type WorldMap = components["schemas"]["WorldMap"];

// A place whose servers have no city or region label comes without a name:
// it is called after the city nearest it.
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

// A log view hands out a grant for its /live stream. Fetching it again would
// start the viewer over with an empty book, so it is read once each time the
// page opens, and the page's live refresh leaves it alone. It is read again
// only when the containers it streams are no longer the current ones
// (useFollowContainers, against serviceLogContainers or projectLogContainers),
// and when its grant lapsed (useLive).
const stream = {
  staleTime: Infinity,
  gcTime: 0,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  meta: { stream: true }
} as const;

// A history read is never retried, so the 503 E_HISTORY_UNAVAILABLE answer
// shows at once. Its code is in the
// ApiError's body, which historyCode (components/charts/history-state.tsx)
// reads. Each one costs ClickHouse queries, so the page's live refresh
// leaves it alone (meta.history, see AutoRefresh): the charts, tiles and
// tops ask again once a minute while shown, and a query's rows only when
// asked. An answer counts as new for 30 s, so coming back to the tab
// doesn't ask for every chart again between two of those.
const history = {
  retry: false,
  staleTime: 30_000,
  meta: { history: true }
} as const;
const polled = { ...history, refetchInterval: 60_000 } as const;

// Every read the pages make, each under its cache key. A key starts with
// what it is about, so a change can drop or refresh everything under it. A
// filtered list keeps showing the last answer while a new filter loads.
export const queries = {
  session: () =>
    queryOptions({
      queryKey: ["session"],
      queryFn: () => data(api.GET("/api/session"))
    }),
  // The top bar's search. A miss isn't worth asking again: the next key
  // asks anew.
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
  // Which of a project's services reach which, by their variables.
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
  // Each read decrypts every value, so the page's live refresh leaves this
  // one alone (as it does a history read): it is read when the page opens,
  // when the tab comes back into focus, and after a save.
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
  // The containers the service's log view would name now: no grant, so the
  // page's live refresh keeps it current.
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
  // The containers the project's log view would name now, as
  // serviceLogContainers.
  projectLogContainers: (id: string) =>
    queryOptions({
      queryKey: ["projects", id, "log-containers"],
      queryFn: () =>
        data(api.GET("/api/projects/{id}/logs/containers", path(id))).then(
          (r) => r.ids
        )
    }),
  // No read says which proxies run, so the fleet's view is read again every
  // 5 s while it has none to stream, until one reports.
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
  // The accounts the GitHub App is installed on, asked of GitHub. Its
  // refusal is shown, not retried.
  githubInstallations: () =>
    queryOptions({
      queryKey: ["github", "installations"],
      queryFn: () => data(api.GET("/api/github/installations")),
      retry: false
    }),
  // The repositories the GitHub App can read. GitHub's refusal is shown, not
  // retried.
  githubRepos: () =>
    queryOptions({
      queryKey: ["github", "repos"],
      queryFn: () => data(api.GET("/api/github/repos")),
      retry: false
    }),
  // A repository's branches, for the branch picker. The default branch is
  // offered either way, so a failure only shortens the list.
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
  // History. The range is part of every key, so each range keeps its own
  // answer and a new range keeps showing the last one while it loads.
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
  // Settings → Database: the health of Postgres and ClickHouse, retention
  // and ClickHouse's tables. The table stats cost ClickHouse queries, so the
  // live refresh leaves it alone and it asks again every 15 s instead.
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
  // A filtered page of rows and its histogram, in a project or, with a
  // null projectId, across the fleet. Like the history reads it is never
  // retried; a 422's {code, message, pos} (E_PARSE, E_UNKNOWN_SOURCE, ...)
  // stays in the ApiError's body, as does 503 E_HISTORY_UNAVAILABLE.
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
