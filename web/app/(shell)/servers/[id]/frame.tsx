"use client";

import { useQuery } from "@tanstack/react-query";
import { usePathname } from "next/navigation";
import { createContext, use } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { StateIcon } from "@/components/board";
import { useCrumbs } from "@/components/crumbs";
import { Badge, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { Tabs } from "@/components/ui/tabs";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";

type Server = components["schemas"]["ServerDetail"];

const ServerContext = createContext<Server | null>(null);

// useServer is the server the frame around the page has read.
export const useServer = (): Server => {
  const server = use(ServerContext);
  if (!server) throw new Error("useServer is only for pages in ServerFrame");
  return server;
};

// useServerCrumbs names the page: Servers, this server, then the page's own.
export const useServerCrumbs = (
  ...more: { label: string; href?: string }[]
) => {
  const server = useServer();
  useCrumbs([
    { label: "Servers", href: "/servers" },
    { label: server.short_name, href: `/servers/${server.id}` },
    ...more
  ]);
};

// The server pages' tabs, by the path under /servers/[id]: Overview is the
// server page itself.
const TABS = [
  ["", "Overview"],
  ["apps", "Apps"],
  ["containers", "Containers"],
  ["settings", "Settings"]
] as const;

// ServerFrame is what every page of one server shares: its name and state,
// where it is, and the tabs. The pages under it come once the server is read.
export const ServerFrame = ({ children }: { children: React.ReactNode }) => {
  const id = useIdParam();
  const pathname = usePathname();
  const read = useQuery(queries.server(id));
  const server = read.data;
  if (!server) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }
  const base = `/servers/${server.id}`;
  const here = pathname === base ? "" : pathname.slice(base.length + 1);
  const counts: Partial<Record<(typeof TABS)[number][0], number>> = {
    apps: server.board.groups.flatMap((g) => g.cells).length,
    containers: server.placements.length
  };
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
        meta={
          <>
            {server.stale ? (
              <Badge>
                <StateIcon state="stale" />
                Silent
              </Badge>
            ) : !server.reporting ? (
              <Badge>No agent yet</Badge>
            ) : (
              <Badge tone="ok">Reporting</Badge>
            )}{" "}
            {server.roles.map((r) => (
              <Badge key={r}>{r}</Badge>
            ))}
          </>
        }
      />
      <div className="-mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-ink-muted">
        {place && <span>{place}</span>}
        <span className="font-mono">{server.hostname}</span>
        {server.roles.includes("control") && <span>Runs Meridian itself</span>}
      </div>
      <Tabs
        label="Server"
        tabs={TABS.map(([path, label]) => ({
          href: path ? `${base}/${path}` : base,
          label,
          current: path
            ? here === path || here.startsWith(`${path}/`)
            : here === "",
          count: counts[path]
        }))}
      />
      <ServerContext value={server}>{children}</ServerContext>
    </div>
  );
};
