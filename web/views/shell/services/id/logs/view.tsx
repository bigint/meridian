import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { explorerHref, type Filters } from "@/components/explorer/filters";
import { Icon } from "@/components/icon";
import { LogStream } from "@/components/logs/log-stream";
import { LogVolume, useLogVolumeRead } from "@/components/logs/volume";
import { EmptyState } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { wentLive } from "@/components/service/deployment";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { useFollowContainers } from "@/lib/use-live";
import { shortId } from "@/lib/uuid";
import { useDeployments, useService, useServiceCrumbs } from "../frame";

export const ServiceLogsView = () => {
  const detail = useService();
  const list = useDeployments();
  useServiceCrumbs({ label: "Logs" });
  const logs = useQuery(queries.serviceLogs(detail.id));
  // Read again once the containers differ from the ones streamed, so the stream follows deploys.
  const containers = useQuery(queries.serviceLogContainers(detail.id));
  useFollowContainers(
    queries.serviceLogs(detail.id).queryKey,
    logs.data,
    containers.data
  );
  const newest = list[0];
  const deploys = useMemo(
    () =>
      list
        .filter((d) => d.finished_at && wentLive(d))
        .map((d) => ({
          at: Date.parse(d.finished_at as string) / 1000,
          label: `#${shortId(d.id)}`,
          deployment_id: d.id
        })),
    [list]
  );
  const projectId = detail.project.id;
  const filters: Filters = { source: "logs", service: detail.id };
  const volume = useLogVolumeRead(projectId, filters);
  if (!logs.data || !settled([volume])) return <Pending queries={[logs]} />;
  const view = logs.data;
  const explorer = explorerHref(projectId, filters, "30d");
  const days = view.log_days;
  const streamed = view.sources.length;
  return (
    <>
      <AutoRefresh topics={[`service:${detail.id}`]} />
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
