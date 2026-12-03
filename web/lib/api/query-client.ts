import { MutationCache, QueryCache, QueryClient } from "@tanstack/react-query";
import { safeReturnTo } from "@/lib/return-to";
import { ApiError, isStatus } from "./client";

declare module "@tanstack/react-query" {
  interface Register {
    defaultError: Error;
    // stream: a log view, whose grant opens a /live stream; history: a
    // ClickHouse read, which keeps its own pace (see queries).
    queryMeta: { stream?: boolean; history?: boolean };
    // signingIn: the sign-in and first-run forms, where a 401 is the answer
    // they show, not a session that ended.
    mutationMeta: { signingIn?: boolean };
  }
}

// Pages a 401 never sends anyone away from: they are where it sends them.
const signInPages = new Set(["/sign-in", "/setup"]);
let leaving = false;

// startOver opens path as a fresh page load, not a router push: signing in
// or out ends one session's page, so nothing the browser kept for it, in
// the query cache or the router's, outlives it.
export const startOver = (path: string): void => {
  window.location.assign(path);
};

// signInPath is the sign-in page that comes back to here, a path and its
// query, or to / when here would leave the site.
const signInPath = (here: string): string => {
  return `/sign-in?return_to=${encodeURIComponent(safeReturnTo(here))}`;
};

// signInAgain sends the person to sign in when the API says the session is
// over, to come back to this page. The proxy only looks for the cookie; the
// API alone says whether it still signs anyone in.
const signInAgain = (error: unknown): void => {
  if (!isStatus(error, 401) || leaving) return;
  const { pathname, search } = window.location;
  if (signInPages.has(pathname)) return;
  leaving = true;
  startOver(signInPath(pathname + search));
};

// A 4xx says what is wrong with the request, so asking again can't help. A
// dropped connection or a 5xx gets two more tries.
const retry = (failures: number, error: Error): boolean => {
  if (error instanceof ApiError && error.status < 500) return false;
  return failures < 2;
};

export const makeQueryClient = (): QueryClient => {
  return new QueryClient({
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
};
