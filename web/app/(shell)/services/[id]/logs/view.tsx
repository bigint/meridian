"use client";

import { useQuery } from "@tanstack/react-query";
import { LogsViewer } from "@/components/logs-viewer";
import { EmptyState } from "@/components/page";
import { Pending } from "@/components/pending";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { ServiceHeader } from "../service-header";

// The Logs tab: the service's container, live.
export function ServiceLogsView() {
  const id = useIdParam();
  const service = useQuery(queries.service(id));
  const list = useQuery(queries.deployments(id));
  const logs = useQuery(queries.serviceLogs(id));
  if (!service.data || !list.data || !logs.data) {
    return (
      <div data-wide="">
        <Pending queries={[service, list, logs]} />
      </div>
    );
  }
  const detail = service.data;
  const view = logs.data;
  return (
    // A fragment: the viewer fills the page only as a child of main.
    <>
      <ServiceHeader
        service={detail}
        deployments={list.data.deployments}
        tab="logs"
      />
      {view.sources.length > 0 ? (
        <LogsViewer view={view} />
      ) : (
        <EmptyState
          title={`No container reported for ${detail.name}`}
          icon="logs"
        >
          Logs appear here once its node reports the running container.
        </EmptyState>
      )}
    </>
  );
}
