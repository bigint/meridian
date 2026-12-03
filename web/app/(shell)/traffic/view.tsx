"use client";

import { useQuery } from "@tanstack/react-query";
import { LogsViewer } from "@/components/logs-viewer";
import { EmptyState, PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";

// Every app's requests at once, as Torii logs them across the fleet.
export function TrafficView() {
  const read = useQuery(queries.traffic());
  const view = read.data;
  if (!view) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }
  const n = view.sources.length;
  const where =
    n < view.proxy_servers
      ? `the first ${n} of ${view.proxy_servers} servers`
      : pluralize(n, "server");
  return (
    <>
      <PageHeader
        title="Traffic"
        meta={`Every app, through Torii on ${where}`}
      />
      {n > 0 ? (
        <LogsViewer
          view={view}
          streams={false}
          empty="No requests yet. Each one any app serves shows up here, with the server and container that answered."
        />
      ) : (
        <EmptyState title="No Torii reported" icon="traffic">
          Traffic appears here once an agent reports Torii on a server.
        </EmptyState>
      )}
    </>
  );
}
