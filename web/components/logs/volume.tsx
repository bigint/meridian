import { useQuery } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import {
  Chart,
  type ChartDeploy,
  type ChartSeries
} from "@/components/charts/chart";
import type { ChartTone, Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import type { Filters } from "@/components/explorer/filters";
import { type QueryResult, queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";

const LEVELS: { key: string; label: string; tone: ChartTone }[] = [
  { key: "info", label: "Info", tone: "1" },
  { key: "debug", label: "Debug", tone: "mute" },
  { key: "warn", label: "Warn", tone: "warn" },
  { key: "error", label: "Error", tone: "bad" }
];

// The query's lines by level in each step of its histogram, the levels with
// any lines in the range.
export const levelSeries = (
  result: QueryResult
): {
  series: ChartSeries[];
  totals: Record<string, number>;
} => {
  const totals: Record<string, number> = {};
  for (const bucket of result.histogram.buckets)
    for (const [k, n] of Object.entries(bucket.counts))
      totals[k] = (totals[k] ?? 0) + n;
  const series = LEVELS.filter(
    (l) => l.key !== "debug" || (totals.debug ?? 0) > 0
  ).map((l) => ({
    key: l.key,
    label: l.label,
    tone: l.tone,
    points: result.histogram.buckets.map(
      (b) => [b.t, b.counts[l.key] ?? 0] as const
    )
  }));
  return { series, totals };
};

// The time now, to the minute: moves the hour's window along.
const useMinute = (): number => {
  const [minute, setMinute] = useState(() => Math.floor(Date.now() / 60_000));
  useEffect(() => {
    const timer = setInterval(
      () => setMinute(Math.floor(Date.now() / 60_000)),
      60_000
    );
    return () => clearInterval(timer);
  }, []);
  return minute;
};

// Log lines per minute over the last hour, by level, from the filters'
// histogram, with the service's deploys in that hour marked.
//
// Its read, for the page to wait on: the chart sits above the lines, so it
// landing late would push them down.
export const useLogVolumeRead = (projectId: string, filters: Filters) => {
  const minute = useMinute();
  const to = (minute + 1) * 60;
  return useQuery(
    queries.runQuery(projectId, {
      ...filters,
      from: to - 3600,
      to,
      limit: 1
    })
  );
};

export const LogVolume = ({
  projectId,
  filters,
  deploys
}: {
  projectId: string;
  filters: Filters;
  deploys: readonly ChartDeploy[];
}) => {
  const read = useLogVolumeRead(projectId, filters);
  return (
    <section
      className="rounded-card border border-line bg-canvas px-4 pt-3.5 pb-3"
      aria-label="Log volume"
    >
      <HistoryState query={read}>
        {(result) => {
          const { series, totals } = levelSeries(result);
          const all = Object.values(totals).reduce((a, b) => a + b, 0);
          const inRange = deploys.filter((d) => {
            const at =
              typeof d.at === "number" ? d.at : Date.parse(d.at) / 1000;
            return at >= result.from && at <= result.to;
          });
          const sub = [
            pluralize(totals.error ?? 0, "error"),
            pluralize(totals.warn ?? 0, "warning"),
            ...inRange.map((d) => `deploy ${d.label} marked`)
          ].join(" · ");
          const range: Range = "1h";
          return (
            <Chart
              title="Log lines per minute"
              value={`${pluralize(all, "line")} in the last hour`}
              sub={sub}
              kind="bars"
              unit="count"
              series={series}
              deploys={inRange}
              range={range}
              from={result.from}
              to={result.to}
              height={90}
              bare
            />
          );
        }}
      </HistoryState>
    </section>
  );
};
