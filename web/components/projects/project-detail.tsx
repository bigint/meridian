"use client";

import { useQueries, useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { Chart } from "@/components/charts/chart";
import { formatValue, RANGE_NOTE } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { ChartGrid } from "@/components/charts/stat-tile";
import { EmptyState } from "@/components/page";
import { nowOf } from "@/components/service/window";
import { ButtonLink } from "@/components/ui/button";
import { dotClass } from "@/components/ui/status";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { isBusy } from "@/lib/states";
import type { ServiceSummary } from "./data";
import { useProject, useProjectCrumbs } from "./frame";
import { ProjectStats } from "./project-stats";
import { RecentActivity } from "./recent-activity";
import { ServiceCard } from "./service-card";

type Cell = components["schemas"]["BoardCell"];

// A project's Services tab: its services with what each is doing, and its
// charts. The frame around it has the header and tabs.
export const ProjectDetail = () => {
  const project = useProject();
  const id = project.id;
  useProjectCrumbs();
  const [range, setRange] = useRange("24h");
  const summary = useQuery(
    queries.historySummary({ scope: "project", id, range })
  );
  const series = useQuery(
    queries.historySeries({
      scope: "project",
      id,
      metrics: "cpu,memory,requests",
      range,
      by: "service"
    })
  );
  const board = useQuery(queries.board({ project: id }));
  const events = useQuery(queries.projectEvents(id));
  const services = project.services;
  const deploys = useQueries({
    queries: services.map((s) => queries.deployments(s.id))
  });

  // Each service's cells on the board, by its id.
  const cells = board.data?.groups.flatMap((g) => g.cells) ?? [];
  const cellsOf = (s: ServiceSummary): Cell[] =>
    cells.filter((c) => c.service_id === s.id);
  const serverIds = [
    ...new Set(
      services.flatMap((s) =>
        cellsOf(s)
          .filter((c) => c.state !== "missing")
          .map((c) => c.server_id)
      )
    )
  ];
  const busy = services.filter((s) => isBusy(s.status)).length;
  const active = services.filter((s) => s.status === "active").length;
  const drifted = services.filter((s) =>
    cellsOf(s).some((c) => c.state === "drifted")
  );

  const lines = series.data?.series ?? [];
  const lineOf = (metric: string, service: string) =>
    lines.find((l) => l.metric === metric && l.group === String(service));
  const byMetric = (metric: string) => lines.filter((l) => l.metric === metric);
  // The charts' lines, kept between renders so a chart redraws only when
  // its data changes.
  const charted = useMemo(() => {
    const all = series.data?.series ?? [];
    const of = (metric: string) => all.filter((l) => l.metric === metric);
    return { requests: of("requests"), memory: of("memory") };
  }, [series.data]);
  // A metric now, all services: only the project's services as they are
  // (not a deleted one's line), each at its newest complete step.
  const live = new Set(services.map((s) => String(s.id)));
  const nowTotal = (metric: string) => {
    const step = series.data?.step;
    if (step == null) return null;
    let sum: number | null = null;
    for (const l of byMetric(metric)) {
      if (!l.group || !live.has(l.group)) continue;
      const v = nowOf(l.points, step);
      if (v != null) sum = (sum ?? 0) + v;
    }
    return sum;
  };

  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
          <span className={dotClass("accent")} aria-hidden="true" />
          Deploys marked on every chart
        </span>
      </div>

      <HistoryState query={summary}>
        {(data) => (
          <ProjectStats data={data} range={range} servers={serverIds.length} />
        )}
      </HistoryState>

      <section className="flex flex-col gap-3" aria-labelledby="services-h">
        <div className="flex flex-wrap items-baseline gap-2.5">
          <h2 id="services-h" className="text-sm font-semibold">
            Services
          </h2>
          <span className="text-xs text-ink-muted">
            {[
              active > 0 && `${active} active`,
              busy > 0 && `${busy} deploying`,
              drifted.length > 0 &&
                `${drifted.map((s) => s.name).join(", ")} drifted`
            ]
              .filter(Boolean)
              .join(" · ")}
          </span>
        </div>
        {services.length === 0 ? (
          <EmptyState
            title="No services yet"
            icon="apps"
            action={
              <ButtonLink href={`/projects/${id}/new`}>
                Add a service
              </ButtonLink>
            }
          >
            Add one from a GitHub repo, which Meridian builds, or from an image.
          </EmptyState>
        ) : (
          <div className="grid grid-cols-auto-md gap-4">
            {services.map((s, i) => (
              <ServiceCard
                key={s.id}
                service={s}
                latest={deploys[i]?.data?.deployments[0]}
                cells={cellsOf(s)}
                servers={board.data?.servers ?? []}
                spark={{
                  cpu: lineOf("cpu", s.id),
                  memory: lineOf("memory", s.id),
                  requests: lineOf("requests", s.id)
                }}
                history={series}
                step={series.data?.step}
                quiet={historyCode(summary.error) !== null}
                range={range}
              />
            ))}
          </div>
        )}
      </section>

      {services.length > 0 && historyCode(summary.error) === null && (
        <ChartGrid label="Project charts">
          <HistoryState query={series}>
            {(data) => (
              <>
                <Chart
                  title="Requests by service"
                  value={formatValue(nowTotal("requests"), "req/min")}
                  sub="now, all services"
                  kind="line"
                  unit="req/min"
                  series={charted.requests}
                  deploys={data.deploys}
                  range={range}
                  from={data.from}
                  to={data.to}
                />
                <Chart
                  title="Memory by service"
                  value={formatValue(nowTotal("memory"), "bytes")}
                  sub="now, all services"
                  kind="area"
                  unit="bytes"
                  series={charted.memory}
                  deploys={data.deploys}
                  range={range}
                  from={data.from}
                  to={data.to}
                />
              </>
            )}
          </HistoryState>
        </ChartGrid>
      )}

      <RecentActivity events={(events.data?.events ?? []).slice(0, 6)} />
    </div>
  );
};
