import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Outlet } from "@tanstack/react-router";
import { CrumbsProvider } from "@/components/crumbs";
import { ErrorPage } from "@/components/route-states";
import { Sidebar } from "@/components/sidebar";
import { SkipLink } from "@/components/skip-link";
import { Topbar } from "@/components/topbar";
import { queries } from "@/lib/api/queries";
import { readCookie } from "@/lib/cookie";
import { cx } from "@/lib/cx";

// The shell around every signed-in page: a skip link, the sidebar, the top
// bar and the page itself, with the breadcrumbs a page sets in between. The
// collapsed sidebar comes from a cookie, read before the first render, so a
// reload shows no flicker; who is signed in, like everything else, the
// browser asks the API. The grid's columns are the shell exception in
// app.css. A page marked data-wide (the board, the map, logs) takes the whole
// width. main takes focus (tabIndex -1) so the skip link lands there.
//
// Until who is signed in and the servers list have answered, the shell is
// laid out but not shown: the account button and the sidebar's fleet footer
// would otherwise land after the first paint and push the search box and
// the sidebar around. The page is in it all along, so its reads start at
// once rather than after these. A read that fails shows the shell anyway.
const ShellLayout = () => {
  const collapsed = readCookie("sidebar") === "collapsed";
  const session = useQuery(queries.session());
  const servers = useQuery(queries.servers());
  const ready = !session.isPending && !servers.isPending;

  return (
    <CrumbsProvider>
      <SkipLink />
      <div
        className={cx("lg:grid lg:min-h-svh", !ready && "invisible")}
        data-shell=""
        data-collapsed={collapsed ? "" : undefined}
      >
        <Sidebar collapsed={collapsed} />
        <div className="min-w-0">
          <Topbar />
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
