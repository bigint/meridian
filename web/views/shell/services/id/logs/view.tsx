import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { explorerHref, type Filters } from "@/components/explorer/filters";
import { Icon } from "@/components/icon";
import { LogStream } from "@/components/logs/log-stream";
import { LogVolume, useLogVolumeRead } from "@/components/logs/volume";
import { EmptyState } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { useFollowContainers } from "@/lib/use-live";
import { shortId } from "@/lib/uuid";
import { useDeployments, useService, useServiceCrumbs } from "../frame";

// The Logs tab: the service's newest stored lines, then its containers'
// lines live.
export const ServiceLogsView = () => {
  const detail = useService();
  const list = useDeployments();
  useServiceCrumbs({ label: "Logs" });
  const logs = useQuery(queries.serviceLogs(detail.id));
  // A deploy starts new containers and retires the old ones, and a server
  // reports each change in its next snapshot: once the containers the view
  // would name differ from the ones it streams, it is read again, so the
  // stream follows the containers that run now.
  const containers = useQuery(queries.serviceLogContainers(detail.id));
  useFollowContainers(
    queries.serviceLogs(detail.id).queryKey,
    logs.data,
    containers.data
  );
  const newest = list[0];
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
          label: `#${shortId(d.id)}`,
          deployment_id: d.id
        })),
    [list]
  );
  const projectId = detail.project.id;
  const filters: Filters = { source: "logs", service: detail.id };
  const volume = useLogVolumeRead(projectId, filters);
  // The volume chart sits above the lines, so the tab waits for it too and
  // shows whole.
  if (!logs.data || !settled([volume])) return <Pending queries={[logs]} />;
  const view = logs.data;
  const explorer = explorerHref(projectId, filters, "30d");
  const days = view.log_days;
  const streamed = view.sources.length;
  return (
    <>
      <AutoRefresh />
      {streamed > 0 ? (
        <LogStream
          view={view}
          name={detail.name}
          history={{ projectId, filters }}
          containers
          explorer={explorer}
          chart={
            <LogVolume
              projectId={projectId}
              filters={filters}
              deploys={deploys}
            />
          }
          foot={(_, mode) => {
            const merged = view.hidden
              ? `Merged from ${streamed} of the ${streamed + view.hidden} ${detail.name} containers, newest at the bottom.`
              : `Merged from every ${detail.name} container, newest at the bottom.`;
            if (mode === "unavailable" || mode === "error")
              return `${merged} Stored lines can't be read now; these stream live from each server.`;
            return `${merged} Lines above the divider are stored${days ? ` for ${days} days` : ""}; lines below it stream live from each server.`;
          }}
        />
      ) : (
        <EmptyState
          title={`No container reported for ${detail.name}`}
          icon="logs"
          action={
            <span className="flex flex-wrap justify-center gap-2">
              {newest && (
                <ButtonLink href={`/deployments/${newest.id}`}>
                  <Icon name="deploying" />
                  Deployment #{shortId(newest.id)}&apos;s logs
                </ButtonLink>
              )}
              <ButtonLink href={explorer}>
                <Icon name="search" />
                Search stored logs
              </ButtonLink>
            </span>
          }
        >
          Its lines stream here as soon as a server reports a running container.
          What its containers wrote before is kept: in the newest
          deployment&apos;s logs and in the explorer.
        </EmptyState>
      )}
    </>
  );
};
