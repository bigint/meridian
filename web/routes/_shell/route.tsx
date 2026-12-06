import { createFileRoute, Outlet } from "@tanstack/react-router";
import { CrumbsProvider } from "@/components/crumbs";
import { ErrorPage } from "@/components/route-states";
import { Sidebar } from "@/components/sidebar";
import { SkipLink } from "@/components/skip-link";
import { Topbar } from "@/components/topbar";
import { readCookie } from "@/lib/cookie";
import { themeFrom } from "@/lib/theme";

// The shell around every signed-in page: a skip link, the sidebar, the top
// bar and the page itself, with the breadcrumbs a page sets in between. The
// collapsed sidebar and the theme come from cookies, read before the first
// render, so a reload shows no flicker; who is signed in, like everything
// else, the browser asks the API. The grid's columns are the shell exception
// in app.css. A page marked data-wide (the board, the map, logs) takes the
// whole width. main takes focus (tabIndex -1) so the skip link lands there.
const ShellLayout = () => {
  const collapsed = readCookie("sidebar") === "collapsed";
  const theme = themeFrom(readCookie("theme"));

  return (
    <CrumbsProvider>
      <SkipLink />
      <div
        className="lg:grid lg:min-h-svh"
        data-shell=""
        data-collapsed={collapsed ? "" : undefined}
      >
        <Sidebar collapsed={collapsed} />
        <div className="min-w-0">
          <Topbar theme={theme} />
          <main
            id="main"
            tabIndex={-1}
            className="mx-auto flex w-full max-w-310 min-w-0 flex-col gap-5 px-4 py-5 has-data-wide:mx-0 has-data-wide:max-w-none outline-none lg:px-8"
          >
            <Outlet />
          </main>
        </div>
      </div>
    </CrumbsProvider>
  );
};

export const Route = createFileRoute("/_shell")({
  component: ShellLayout,
  errorComponent: ErrorPage
});
