import { createRootRoute, Outlet } from "@tanstack/react-router";
import { Announcer } from "@/components/announcer";
import { ErrorPage, NotFound } from "@/components/route-states";
import { RouteTitle } from "@/components/route-title";
import { Toaster } from "@/components/toaster";
import { Tooltips } from "@/components/tooltips";

// Every page, with the tab's title, the live regions, the tooltip and the
// toasts beside it. Every page reads the API from the browser.
const Root = () => {
  return (
    <>
      <Outlet />
      <RouteTitle />
      <Announcer />
      <Tooltips />
      <Toaster />
    </>
  );
};

export const Route = createRootRoute({
  component: Root,
  errorComponent: ErrorPage,
  notFoundComponent: NotFound
});
