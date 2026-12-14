import { MutationCache, QueryCache, QueryClient } from "@tanstack/react-query";
import { safeReturnTo } from "@/lib/return-to";
import { ApiError, isStatus } from "./client";

declare module "@tanstack/react-query" {
  // biome-ignore lint/style/useConsistentTypeDefinitions: only an interface merges with the library's
  interface Register {
    defaultError: Error;
    // stream: a log view with a /live grant; history: a ClickHouse read with its own pace.
    queryMeta: { stream?: boolean; history?: boolean };
    // signingIn: on these forms a 401 is the answer, not an ended session.
    mutationMeta: { signingIn?: boolean };
  }
}

// A 401 never sends anyone away from these: they are where it sends them.
const signInPages = new Set(["/sign-in", "/setup"]);
const linkPrefixes = ["/join/", "/reset/"];
let leaving = false;

// A full page load, not a router push, so no cache outlives the session.
export const startOver = (path: string): void => {
  window.location.assign(path);
};

const signInPath = (here: string): string => {
  return `/sign-in?return_to=${encodeURIComponent(safeReturnTo(here))}`;
};

// The proxy only checks the cookie exists; only the API knows if it is valid.
const signInAgain = (error: unknown): void => {
  if (!isStatus(error, 401) || leaving) return;
  const { pathname, search } = window.location;
  if (signInPages.has(pathname)) return;
  if (linkPrefixes.some((prefix) => pathname.startsWith(prefix))) return;
  leaving = true;
  startOver(signInPath(pathname + search));
};

// A 4xx won't change on retry; a dropped connection or 5xx gets two more tries.
const retry = (failures: number, error: Error): boolean => {
  if (error instanceof ApiError && error.status < 500) return false;
  return failures < 2;
};

// One client for the tab's life, so a reopened page shows its data while it refetches.
export const queryClient = new QueryClient({
  queryCache: new QueryCache({ onError: signInAgain }),
  mutationCache: new MutationCache({
    onError: (error, _variables, _context, mutation) => {
      if (!mutation.meta?.signingIn) signInAgain(error);
    }
  }),
  defaultOptions: {
    queries: { staleTime: 5_000, retry },
    mutations: { retry: false }
  }
});
