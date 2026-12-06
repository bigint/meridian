import { useQueries, useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import {
  HistoryUnavailable,
  historyCode
} from "@/components/charts/history-state";
import { EmptyState } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { useProject, useProjectCrumbs } from "./frame";
import { ServiceCard } from "./service-card";

// The span read for each card's figures now: the shortest, so "now" is the
// newest 30 s.
const RANGE = "1h";

// A project's Services tab: its services as a grid of cards, each with its
// figures now. The charts are on the Metrics tab.
export const ProjectServices = () => {
  const project = useProject();
  useProjectCrumbs();
  const services = project.services;
  const board = useQuery(queries.board({ project: project.id }));
  const deploys = useQueries({
    queries: services.map((s) => queries.deployments(s.id))
  });
  const series = useQuery(
    queries.historySeries({
      scope: "project",
      id: project.id,
      metrics: "cpu,memory,requests",
      range: RANGE,
      by: "service"
    })
  );

  if (services.length === 0) {
    return (
      <EmptyState
        title="No services yet"
        icon="apps"
        action={
          <ButtonLink href={`/projects/${project.id}/new`}>
            Add a service
          </ButtonLink>
        }
      >
        Add one from a GitHub repo, which Meridian builds, or from an image.
      </EmptyState>
    );
  }

  // The cards show once their placements, deploys and figures have answered,
  // so none grows as its own lands.
  if (!settled([board, ...deploys, series])) return <Spinner />;

  const cells = board.data?.groups.flatMap((g) => g.cells) ?? [];
  const lines = series.data?.series;
  const lineOf = (metric: string, service: string) =>
    lines?.find((l) => l.metric === metric && l.group === service);
  return (
    <div className="flex flex-col gap-4">
      <AutoRefresh />
      {historyCode(series.error) === "unavailable" && <HistoryUnavailable />}
      <div className="grid grid-cols-auto-md gap-4">
        {services.map((s, i) => (
          <ServiceCard
            key={s.id}
            service={s}
            latest={deploys[i]?.data?.deployments[0]}
            cells={cells.filter((c) => c.service_id === s.id)}
            servers={board.data?.servers ?? []}
            spark={
              lines
                ? {
                    cpu: lineOf("cpu", s.id),
                    memory: lineOf("memory", s.id),
                    requests: lineOf("requests", s.id)
                  }
                : null
            }
            step={series.data?.step}
          />
        ))}
      </div>
    </div>
  );
};
