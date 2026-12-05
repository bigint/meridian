import {
  createRouter,
  parseSearchWith,
  stringifySearchWith
} from "@tanstack/react-router";
import { ShellError, ShellNotFound } from "@/components/route-states";
import { routeTree } from "./routeTree.gen";

// The app's router. A page that throws says so in its own place, inside
// whatever frames it (the shell's sidebar and top bar stay). A not-found
// thrown while a page renders (notFound() in lib/navigation.ts) is caught only
// by a route that names its own notFoundComponent, so every route in the
// shell names ShellNotFound; the default here is for addresses no route
// matches. Search strings are kept exactly as typed: the views read them as
// URLSearchParams, so nothing is parsed as JSON or written back changed.
export const router = createRouter({
  routeTree,
  scrollRestoration: true,
  defaultErrorComponent: ShellError,
  defaultNotFoundComponent: ShellNotFound,
  parseSearch: parseSearchWith((value) => value),
  stringifySearch: stringifySearchWith((value) => String(value))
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
