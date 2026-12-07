import { useQueries, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import {
  HistoryUnavailable,
  historyCode
} from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { EmptyState } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import { useSearchParams } from "@/lib/navigation";
import { isBusy } from "@/lib/states";
import { pluralize } from "@/lib/text";
import { cancelDeployment } from "@/views/shell/services/changes";
import { useProject, useProjectCrumbs } from "./frame";
import { ServicesFlow } from "./services-flow";
import { type ServiceRow, ServicesList } from "./services-list";
import { placedCells, placesOf } from "./where";

// The span read for each service's figures now: the shortest, so "now" is
// the newest 30 s.
const RANGE = "1h";

type View = "flow" | "list";

// A project's Services tab: its services as a drawing of how they reach
// each other (Flow), or as one table (List). The charts are on the Metrics
// tab.
export const ProjectServices = () => {
  const project = useProject();
  useProjectCrumbs();
  const services = project.services;
  const params = useSearchParams();
  const view: View = params.get("view") === "list" ? "list" : "flow";
  const [filter, setFilter] = useState("");
  const [chosen, setChosen] = useState<string | null>(null);
  const board = useQuery(queries.board({ project: project.id }));
  const map = useQuery(queries.map({}));
  const links = useQuery(queries.projectLinks(project.id));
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
  const cancel = useAction({
    run: (id: string) => cancelDeployment(id),
    done: (_, id) => ({ notice: `Deployment ${id} cancelled.` }),
    alert: true
  });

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

  // The views show once their placements, places, links, deploys and
  // figures have answered, so nothing grows as its own lands.
  if (!settled([board, map, links, ...deploys, series])) return <Spinner />;

  const cells = board.data?.cells ?? [];
  const lines = series.data?.series;
  const lineOf = (metric: string, service: string) =>
    lines?.find((l) => l.metric === metric && l.group === service);
  const rows: ServiceRow[] = services.map((s, i) => ({
    service: s,
    latest: deploys[i]?.data?.deployments[0],
    cells: placedCells(cells.filter((c) => c.service_id === s.id)),
    spark: lines
      ? {
          cpu: lineOf("cpu", s.id),
          memory: lineOf("memory", s.id),
          requests: lineOf("requests", s.id)
        }
      : null
  }));
  const places = placesOf(map.data);
  const allLinks = links.data?.links ?? [];
  const query = filter.trim().toLowerCase();
  const shown = query
    ? rows.filter(
        (r) =>
          r.service.name.toLowerCase().includes(query) ||
          (r.service.domain ?? "").toLowerCase().includes(query)
      )
    : rows;
  const shownIds = new Set(shown.map((r) => r.service.id));
  // The panel shows a deploy on its way until one is chosen.
  const first =
    chosen && shownIds.has(chosen)
      ? chosen
      : (shown.find((r) => isBusy(r.service.status))?.service.id ??
        shown[0]?.service.id ??
        null);
  const step = series.data?.step;
  const onCancel = (id: string) => cancel.mutate(id);
  const base = `/projects/${project.id}`;

  return (
    <div className="flex flex-col gap-4">
      <AutoRefresh />
      {historyCode(series.error) === "unavailable" && <HistoryUnavailable />}
      <section
        aria-label="Services"
        className="flex flex-col rounded-card border border-line"
      >
        <div className="flex flex-wrap items-center gap-3 border-b border-line px-3 py-2.5">
          <label htmlFor="services-filter" className="sr-only">
            Filter services
          </label>
          <input
            id="services-filter"
            type="search"
            autoComplete="off"
            className="w-60"
            placeholder="Filter services"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          <span className="text-xs text-ink-muted">
            {query
              ? `${shown.length} of ${pluralize(rows.length, "service")}`
              : pluralize(rows.length, "service")}
            {view === "flow" &&
              allLinks.length > 0 &&
              ` · ${pluralize(allLinks.length, "private link")}`}
          </span>
          <Segmented as="nav" aria-label="View" className="ms-auto">
            <Link
              href={base}
              aria-current={view === "flow" ? "true" : undefined}
              className={segmentClass()}
            >
              <Icon name="link" />
              Flow
            </Link>
            <Link
              href={`${base}?view=list`}
              aria-current={view === "list" ? "true" : undefined}
              className={segmentClass()}
            >
              <Icon name="table" />
              List
            </Link>
          </Segmented>
        </div>
        {shown.length === 0 ? (
          <p className="p-6 text-center text-sm text-ink-muted">
            No service matches “{filter.trim()}”.
          </p>
        ) : view === "flow" ? (
          <div className="p-4">
            <ServicesFlow
              rows={shown}
              links={allLinks.filter(
                (l) => shownIds.has(l.from) && shownIds.has(l.to)
              )}
              places={places}
              step={step}
              chosen={first}
              onChoose={setChosen}
              onCancel={onCancel}
              cancelling={cancel.isPending}
            />
          </div>
        ) : (
          <>
            <ServicesList
              rows={shown}
              places={places}
              step={step}
              onCancel={onCancel}
              cancelling={cancel.isPending}
            />
            <p className="border-t border-line px-4 py-2.5 text-xs text-ink-muted">
              Figures are the last 30 seconds, added up across servers.
            </p>
          </>
        )}
      </section>
    </div>
  );
};
