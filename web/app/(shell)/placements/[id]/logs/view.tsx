"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { Icon } from "@/components/icon";
import { LogsViewer } from "@/components/logs-viewer";
import { Badge, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";

// One container's logs.
export function PlacementLogsView() {
  const id = useIdParam();
  const read = useQuery(queries.placementLogs(id));
  const view = read.data;
  const p = view?.placement;
  if (!view || !p) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }
  return (
    <>
      <PageHeader
        title="Logs"
        meta={
          <>
            <span className="font-mono text-xs">{p.name}</span> on{" "}
            <Link
              href={`/servers/${p.server.id}`}
              className="text-accent hover:underline"
            >
              {p.server.name}
            </Link>
            {!p.running && (
              <>
                {" "}
                <Badge>{p.state || "unknown"}</Badge>
              </>
            )}
          </>
        }
      >
        <ButtonLink href={`/servers/${p.server.id}`} size="small">
          <Icon name="servers" />
          Server
        </ButtonLink>
        {p.app && (
          <ButtonLink
            href={`/services/${p.app.id}/logs`}
            prefetch={false}
            size="small"
          >
            <Icon name="logs" />
            All of {p.app.name}
          </ButtonLink>
        )}
      </PageHeader>
      <LogsViewer view={view} />
    </>
  );
}
