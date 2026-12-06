import { useQuery } from "@tanstack/react-query";
import { createContext, use } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Labels } from "@/components/fleet";
import { Badge, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { type PathTab, PathTabs } from "@/components/ui/path-tabs";
import { StatusBadge } from "@/components/ui/status";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useIdParam } from "@/lib/navigation";
import { driftLook } from "@/lib/states";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";

type Server = components["schemas"]["ServerDetail"];

const ServerContext = createContext<Server | null>(null);

// useServer is the server the frame around the page has read.
export const useServer = (): Server => {
  const server = use(ServerContext);
  if (!server) throw new Error("useServer is only for pages in ServerFrame");
  return server;
};

// useServerCrumbs names the page: Servers, this server, then the page's own,
// and the tab after them.
export const useServerCrumbs = (
  ...more: { label: string; href?: string }[]
) => {
  const server = useServer();
  useDocumentTitle(titleOf(more.at(-1)?.label, server.short_name, "Server"));
  useCrumbs([
    { label: "Servers", href: "/servers" },
    { label: server.short_name, href: `/servers/${server.id}` },
    ...more
  ]);
};

// ServerFrame is what every page of one server shares: its name and state,
// its labels, where it is, and the tabs. The pages under it come once the
// server is read.
export const ServerFrame = ({ children }: { children: React.ReactNode }) => {
  const id = useIdParam();
  const read = useQuery(queries.server(id));
  const server = read.data;
  if (!server) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }
  // The server pages' tabs, by the path under /servers/[id]: Overview is
  // the server page itself.
  const tabs: PathTab[] = [
    { path: "", label: "Overview" },
    {
      path: "apps",
      label: "Services",
      count: server.board.cells.length
    },
    {
      path: "containers",
      label: "Containers",
      count: server.placements.length
    },
    { path: "machine", label: "Machine" },
    { path: "settings", label: "Settings" }
  ];
  const place = [
    server.labels.city,
    server.labels.region,
    server.labels.provider
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={server.short_name}
        icon="servers"
        badge={
          <>
            {server.stale ? (
              <StatusBadge {...driftLook("stale")} tone="warn" label="Silent" />
            ) : !server.reporting ? (
              <Badge>No agent yet</Badge>
            ) : (
              <Badge tone="ok">Reporting</Badge>
            )}
            {server.roles.map((r) => (
              <Badge key={r}>{r}</Badge>
            ))}
            <Labels labels={server.labels} />
          </>
        }
        meta={
          <>
            {place && <span>{place}</span>}
            <span className="font-mono">{server.hostname}</span>
            {server.roles.includes("control") && (
              <span>Runs Meridian itself</span>
            )}
          </>
        }
      />
      <PathTabs label="Server" base={`/servers/${server.id}`} tabs={tabs} />
      <ServerContext value={server}>{children}</ServerContext>
    </div>
  );
};
