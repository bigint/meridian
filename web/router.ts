import { createRouter } from "@tanstack/react-router";
import { ShellError } from "@/components/route-states";
import { routeTree } from "./routeTree.gen";

// The app's router. A page that throws says so in its own place, inside
// whatever frames it (the shell's sidebar and top bar stay).
type Search = Record<string, string | string[]>;

// Search strings stay as typed: the views read them as URLSearchParams, so
// no value is turned into a number, a boolean or JSON, and a key given twice
// stays twice. The router writes the address back from what it parsed, so the
// two have to agree.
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
  defaultErrorComponent: ShellError,
  parseSearch: (search) => parseSearch(search),
  stringifySearch: (search) => stringifySearch(search)
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
  // title: the tab's title while the page has nothing more specific to say
  // (components/route-title.tsx).
  interface StaticDataRouteOption {
    title?: string;
  }
}
