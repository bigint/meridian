import { createRouter } from "@tanstack/react-router";
import { ShellError } from "@/components/route-states";
import { routeTree } from "./routeTree.gen";

type Search = Record<string, string | string[]>;

// Kept as typed: views read URLSearchParams, and the router writes back what it parsed.
const parseSearch = (search: string): Search => {
  const parsed: Search = {};
  for (const [key, value] of new URLSearchParams(search)) {
    const seen = parsed[key];
    parsed[key] = seen === undefined ? value : [...[seen].flat(), value];
  }
  return parsed;
};

const stringifySearch = (search: Record<string, unknown>): string => {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(search)) {
    for (const one of [value].flat()) {
      if (one !== undefined) params.append(key, String(one));
    }
  }
  const query = params.toString();
  return query ? `?${query}` : "";
};

export const router = createRouter({
  routeTree,
  scrollRestoration: true,
  // Another service, deployment, server or project starts over: no state, such as an unsaved
  // edit, carries to it. A layout has only the params up to its own path, so the shell stays.
  defaultRemountDeps: ({ params }) => params,
  defaultErrorComponent: ShellError,
  parseSearch,
  stringifySearch
});

declare module "@tanstack/react-router" {
  // biome-ignore lint/style/useConsistentTypeDefinitions: only an interface merges with the library's
  interface Register {
    router: typeof router;
  }
  // biome-ignore lint/style/useConsistentTypeDefinitions: only an interface merges with the library's
  interface StaticDataRouteOption {
    title?: string;
  }
}
