"use client";

import { useQuery } from "@tanstack/react-query";
import { type Crumb, useCrumbs } from "@/components/crumbs";
import { LogStream } from "@/components/logs/log-stream";
import { explorerHref, quoted } from "@/components/logs/parts";
import { LogVolume } from "@/components/logs/volume";
import { EmptyState } from "@/components/page";
import { Pending } from "@/components/pending";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { hrefOf, ServiceHeader } from "../service-header";

// The Logs tab: the service's newest stored lines from ClickHouse, then its
// containers' lines live. Without ClickHouse, live lines only.
export const ServiceLogsView = () => {
  const id = useIdParam();
  const service = useQuery(queries.service(id));
  const list = useQuery(queries.deployments(id));
  const logs = useQuery(queries.serviceLogs(id));
  const observability = useQuery(queries.observability());
  const crumbs: Crumb[] = [{ label: "Projects", href: "/projects" }];
  if (service.data) {
    const { project, name } = service.data;
    crumbs.push({ label: project.name, href: `/projects/${project.id}` });
    crumbs.push({ label: name, href: hrefOf(id, "deployments") });
    crumbs.push({ label: "Logs" });
  }
  useCrumbs(crumbs);
  if (!service.data || !list.data || !logs.data) {
    return (
      <div data-wide="">
        <Pending queries={[service, list, logs]} />
      </div>
    );
  }
  const detail = service.data;
  const view = logs.data;
  const projectId = detail.project.id;
  const query = `logs{service=${quoted(detail.name)}}`;
  const days = observability.data?.event_days;
  // Deploys that went live, for the volume chart's markers.
  const deploys = list.data.deployments
    .filter(
      (d) => d.finished_at && (d.status === "active" || d.status === "removed")
    )
    .map((d) => ({
      at: d.finished_at as string,
      label: `#${d.id}`,
      deployment_id: d.id
    }));
  return (
    <div className="flex flex-col gap-5">
      <ServiceHeader
        service={detail}
        deployments={list.data.deployments}
        tab="logs"
      />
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
            if (mode === "stored" || mode === "loading")
              return `${merged} Lines above the divider are stored in ClickHouse${days ? ` for ${days} days` : ""}; lines below it stream live from each server.`;
            if (mode === "unavailable" || mode === "error")
              return `${merged} Stored lines can't be read now; these stream live from each server.`;
            return `${merged} Nothing is stored: lines from before you opened this page are not shown.`;
          }}
        />
      ) : (
        <EmptyState
          title={`No container reported for ${detail.name}`}
          icon="logs"
        >
          Logs appear here once its node reports the running container.
        </EmptyState>
      )}
    </div>
  );
};
