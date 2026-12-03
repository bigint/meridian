import { keepPreviousData, queryOptions } from "@tanstack/react-query";
import { api, data } from "./client";
import type { paths } from "./schema";

type QueryOf<P extends keyof paths> = paths[P] extends {
  get: { parameters: { query?: infer Q } };
}
  ? NonNullable<Q>
  : never;

export type BoardQuery = QueryOf<"/api/board">;
export type MapQuery = QueryOf<"/api/map">;

const path = (id: number) => ({ params: { path: { id } } });

// A log view hands out a grant for its /live stream. Fetching it again would
// start the viewer over with an empty book, so it is read once each time the
// page opens, and never refreshed while it is open.
const stream = {
  staleTime: Infinity,
  gcTime: 0,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false,
  meta: { stream: true }
} as const;

// Every read the pages make, each under its cache key. A key starts with
// what it is about, so a change can drop or refresh everything under it. A
// filtered list keeps showing the last answer while a new filter loads.
export const queries = {
  session: () =>
    queryOptions({
      queryKey: ["session"],
      queryFn: () => data(api.GET("/api/session"))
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
      queryFn: () => data(api.GET("/api/map", { params: { query } }))
    }),
  projects: () =>
    queryOptions({
      queryKey: ["projects"],
      queryFn: () => data(api.GET("/api/projects"))
    }),
  project: (id: number) =>
    queryOptions({
      queryKey: ["projects", id],
      queryFn: () => data(api.GET("/api/projects/{id}", path(id)))
    }),
  service: (id: number) =>
    queryOptions({
      queryKey: ["services", id],
      queryFn: () => data(api.GET("/api/services/{id}", path(id)))
    }),
  deployments: (serviceId: number) =>
    queryOptions({
      queryKey: ["services", serviceId, "deployments"],
      queryFn: () =>
        data(api.GET("/api/services/{id}/deployments", path(serviceId)))
    }),
  variables: (serviceId: number) =>
    queryOptions({
      queryKey: ["services", serviceId, "variables"],
      queryFn: () =>
        data(api.GET("/api/services/{id}/variables", path(serviceId)))
    }),
  serviceLogs: (serviceId: number) =>
    queryOptions({
      queryKey: ["services", serviceId, "logs"],
      queryFn: () => data(api.GET("/api/services/{id}/logs", path(serviceId))),
      ...stream
    }),
  placementLogs: (id: number) =>
    queryOptions({
      queryKey: ["placements", id, "logs"],
      queryFn: () => data(api.GET("/api/placements/{id}/logs", path(id))),
      ...stream
    }),
  traffic: () =>
    queryOptions({
      queryKey: ["traffic"],
      queryFn: () => data(api.GET("/api/traffic")),
      ...stream
    }),
  buildLog: (deploymentId: number) =>
    queryOptions({
      queryKey: ["deployments", deploymentId, "build-log"],
      queryFn: () =>
        data(api.GET("/api/deployments/{id}/build-log", path(deploymentId)))
    }),
  servers: (query: { q?: string; silent?: boolean }) =>
    queryOptions({
      queryKey: ["servers", query],
      placeholderData: keepPreviousData,
      queryFn: () => data(api.GET("/api/servers", { params: { query } }))
    }),
  server: (id: number) =>
    queryOptions({
      queryKey: ["servers", id],
      queryFn: () => data(api.GET("/api/servers/{id}", path(id)))
    }),
  agentTokens: () =>
    queryOptions({
      queryKey: ["agent-tokens"],
      queryFn: () => data(api.GET("/api/agent-tokens"))
    }),
  events: (query: { action?: string; page?: number }) =>
    queryOptions({
      queryKey: ["events", query],
      placeholderData: keepPreviousData,
      queryFn: () => data(api.GET("/api/events", { params: { query } }))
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
  // A GITHUB_TOKEN lists repositories without an App, so they are asked for
  // even when no App is connected. GitHub's refusal is shown, not retried.
  githubRepos: () =>
    queryOptions({
      queryKey: ["github", "repos"],
      queryFn: () => data(api.GET("/api/github/repos")),
      retry: false
    }),
  // A repository's branches, for the branch picker. The default branch is
  // offered either way, so a failure only shortens the list.
  branches: (repo: string, installation: number) =>
    queryOptions({
      queryKey: ["github", "branches", repo, installation],
      queryFn: async () => {
        const [owner = "", name = ""] = repo.split("/");
        const { branches } = await data(
          api.GET("/api/github/repos/{owner}/{repo}/branches", {
            params: {
              path: { owner, repo: name },
              query: { installation_id: installation || undefined }
            }
          })
        );
        return branches;
      },
      enabled: /^[^/]+\/[^/]+$/.test(repo),
      retry: false
    })
};
