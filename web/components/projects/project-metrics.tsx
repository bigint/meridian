import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { Chart } from "@/components/charts/chart";
import { formatValue, RANGE_NOTE, type Unit } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { ChartGrid } from "@/components/charts/stat-tile";
import { EmptyState } from "@/components/page";
import { Spinner, settled } from "@/components/pending";
import { nowOf } from "@/components/service/window";
import { dotClass } from "@/components/ui/status";
import { queries } from "@/lib/api/queries";
import { useProject, useProjectCrumbs } from "./frame";
import { ProjectStats } from "./project-stats";

// The charts, each a metric with a line per service.
const CHARTS = [
  { metric: "requests", title: "Requests by service", unit: "req/min" },
  { metric: "cpu", title: "CPU by service", unit: "cores" },
  { metric: "memory", title: "Memory by service", unit: "bytes" }
] as const satisfies readonly { metric: string; title: string; unit: Unit }[];

// A project's Metrics tab: its figures over the range, then its charts by
// service.
export const ProjectMetrics = () => {
  const project = useProject();
  const id = project.id;
  useProjectCrumbs({ label: "Metrics" });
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
  const services = project.services;

  // How many servers run one of its services, as the board places them.
  const serviceIds = new Set(services.map((s) => s.id));
  const servers = new Set(
    (board.data?.groups.flatMap((g) => g.cells) ?? [])
      .filter((c) => serviceIds.has(c.service_id) && c.state !== "missing")
      .map((c) => c.server_id)
  ).size;

  // The charts' lines, kept between renders so a chart redraws only when
  // its data changes.
  const lines = useMemo(() => series.data?.series ?? [], [series.data]);
  const byMetric = useMemo(
    () =>
      Object.fromEntries(
        CHARTS.map(({ metric }) => [
          metric,
          lines.filter((l) => l.metric === metric)
        ])
      ),
    [lines]
  );
  // A metric now, all services: only the project's services as they are
  // (not a deleted one's line), each at its newest complete step.
  const live = new Set(services.map((s) => String(s.id)));
  const nowTotal = (metric: string) => {
    const step = series.data?.step;
    if (step == null) return null;
    let sum: number | null = null;
    for (const l of byMetric[metric] ?? []) {
      if (!l.group || !live.has(l.group)) continue;
      const v = nowOf(l.points, step);
      if (v != null) sum = (sum ?? 0) + v;
    }
    return sum;
  };

  if (services.length === 0) {
    return (
      <EmptyState title="No metrics yet" icon="chart">
        A project's figures start once one of its services runs.
      </EmptyState>
    );
  }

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

      {/* The figures and the charts show together, once both reads (and
          the board the figures count servers from) have answered. */}
      {!settled([summary, series, board]) ? (
        <Spinner />
      ) : (
        <>
          <HistoryState query={summary}>
            {(data) => (
              <ProjectStats data={data} range={range} servers={servers} />
            )}
          </HistoryState>

          {historyCode(summary.error) === null && (
            <ChartGrid label="Project charts">
              <HistoryState query={series}>
                {(data) => (
                  <>
                    {CHARTS.map((c) => (
                      <Chart
                        key={c.metric}
                        title={c.title}
                        value={formatValue(nowTotal(c.metric), c.unit)}
                        sub="now, all services"
                        kind={c.metric === "memory" ? "area" : "line"}
                        unit={c.unit}
                        series={byMetric[c.metric] ?? []}
                        deploys={data.deploys}
                        range={range}
                        from={data.from}
                        to={data.to}
                      />
                    ))}
                  </>
                )}
              </HistoryState>
            </ChartGrid>
          )}
        </>
      )}
    </div>
  );
};
