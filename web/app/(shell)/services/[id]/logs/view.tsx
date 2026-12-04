"use client";

import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { LogStream } from "@/components/logs/log-stream";
import { explorerHref, quoted } from "@/components/logs/parts";
import { LogVolume } from "@/components/logs/volume";
import { EmptyState } from "@/components/page";
import { Pending } from "@/components/pending";
import { queries } from "@/lib/api/queries";
import { useDeployments, useService, useServiceCrumbs } from "../frame";

// The Logs tab: the service's newest stored lines, then its containers'
// lines live.
export const ServiceLogsView = () => {
  const detail = useService();
  const list = useDeployments();
  useServiceCrumbs({ label: "Logs" });
  const logs = useQuery(queries.serviceLogs(detail.id));
  // Deploys that went live, for the volume chart's markers.
  const deploys = useMemo(
    () =>
      list
        .filter(
          (d) =>
            d.finished_at && (d.status === "active" || d.status === "removed")
        )
        .map((d) => ({
          at: d.finished_at as string,
          label: `#${d.id}`,
          deployment_id: d.id
        })),
    [list]
  );
  if (!logs.data) return <Pending queries={[logs]} />;
  const view = logs.data;
  const projectId = detail.project.id;
  const query = `logs{service=${quoted(detail.name)}}`;
  const days = view.log_days;
  return (
    <>
      {view.sources.length > 0 ? (
        <LogStream
          view={view}
          name={detail.name}
          history={{ projectId, query }}
          containers
          explorer={explorerHref(projectId, query, "30d")}
          chart={
            <LogVolume projectId={projectId} query={query} deploys={deploys} />
          }
          foot={(_, mode) => {
            const merged = `Merged from every ${detail.name} container, newest at the bottom.`;
            if (mode === "unavailable" || mode === "error")
              return `${merged} Stored lines can't be read now; these stream live from each server.`;
            return `${merged} Lines above the divider are stored${days ? ` for ${days} days` : ""}; lines below it stream live from each server.`;
          }}
        />
      ) : (
        <EmptyState
          title={`No container reported for ${detail.name}`}
          icon="logs"
        >
          Logs appear here once its server reports the running container.
        </EmptyState>
      )}
    </>
  );
};
