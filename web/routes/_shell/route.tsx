import { useQuery } from "@tanstack/react-query";
import { createFileRoute, Outlet } from "@tanstack/react-router";
import { HoverSyncProvider } from "@/components/charts/hover-sync";
import { CrumbsProvider } from "@/components/crumbs";
import { ErrorPage } from "@/components/route-states";
import { Sidebar } from "@/components/sidebar";
import { SkipLink } from "@/components/skip-link";
import { Topbar } from "@/components/topbar";
import { queries } from "@/lib/api/queries";
import { readCookie } from "@/lib/cookie";
import { cx } from "@/lib/cx";

// Hidden until the user and servers answer, so late header and footer parts don't push things.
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
            <HoverSyncProvider>
              <Outlet />
            </HoverSyncProvider>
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
