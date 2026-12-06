import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import { ChartGrid } from "@/components/charts/stat-tile";
import { averageRate } from "@/components/traffic/series";
import { pluralize } from "@/lib/text";
import {
  fleetNow,
  type HistoryLine,
  type HistorySeries,
  type HistorySummary,
  last,
  line,
  mean,
  tile,
  values
} from "./figures";
import { useFleetHour } from "./fleet-now";

const NONE: ChartSeries[] = [];

// The 2xx and 3xx a step: every request less the 4xx and 5xx. The rollup
// keeps only those two classes, so the rest can't be split further.
const rest = (
  all: HistoryLine | undefined,
  minus: (HistoryLine | undefined)[]
): ChartSeries | null => {
  if (!all) return null;
  return {
    key: "rest",
    label: "2xx/3xx",
    tone: "ok",
    points: all.points.map(([t, v]) => {
      if (v == null) return [t ?? null, null];
      const off = minus.reduce(
        (sum, l) => sum + (l?.points.find((p) => p[0] === t)?.[1] ?? 0),
        0
      );
      return [t ?? null, Math.max(v - off, 0)];
    })
  };
};

// The latency lines: p50, p95 and a dashed p99.
const latencyOf = (series: HistorySeries): ChartSeries[] => {
  const shade = (key: string, tone: ChartSeries["tone"], dash = false) => {
    const l = line(series, key);
    return l ? [{ ...l, tone, dash }] : [];
  };
  return [
    ...shade("p50", "2"),
    ...shade("p95", "1"),
    ...shade("p99", "3", true)
  ];
};

// Requests by status class: 2xx/3xx, then 4xx and 5xx.
const statusesOf = (series: HistorySeries): ChartSeries[] => {
  const e4 = line(series, "errors_4xx");
  const e5 = line(series, "errors_5xx");
  const ok = rest(line(series, "requests"), [e4, e5]);
  return [
    ...(ok ? [ok] : []),
    ...(e4 ? [{ ...e4, label: "4xx", tone: "warn" as const }] : []),
    ...(e5 ? [{ ...e5, label: "5xx", tone: "bad" as const }] : [])
  ];
};

// The fleet's four charts: requests by status, CPU of the busiest servers,
// memory against what the servers have, and response time.
export const FleetCharts = ({
  range,
  series,
  byServer,
  summary
}: {
  range: Range;
  series: HistorySeries;
  byServer: HistorySeries | undefined;
  summary: HistorySummary | undefined;
}) => {
  const at = { range, from: series.from, to: series.to };
  const deploys = series.deploys;

  // The charts' inputs are kept between renders, so a chart redraws only
  // when its data changes.
  const requests = line(series, "requests");
  const statuses = useMemo(() => statusesOf(series), [series]);

  const servers = useMemo(
    () => (byServer?.series ?? []).filter((s) => s.group !== "other"),
    [byServer]
  );
  const more = (byServer?.series ?? []).length > servers.length;
  const busiest = useMemo(() => servers.slice(0, 3), [servers]);
  const peak =
    busiest[0] && values(busiest[0]).length
      ? Math.max(...values(busiest[0]))
      : null;
  const fleetCpu = mean(values(line(series, "cpu_percent")));

  const memory = line(series, "memory");
  const memorySeries = useMemo(
    (): ChartSeries[] => (memory ? [{ ...memory, tone: "3" }] : NONE),
    [memory]
  );
  // Used and total now, from the same read as the sidebar's.
  const now = fleetNow(useFleetHour())?.memory;
  const total = now?.total;
  const limit = useMemo(
    () =>
      total != null
        ? {
            value: total * 0.9,
            label: `${formatValue(total * 0.9, "bytes")}, 90% of capacity`
          }
        : undefined,
    [total]
  );
  // The peak takes in now: the range's steps are averages, and now may be
  // higher than any of them.
  const memPeak = values(memory).length
    ? Math.max(...values(memory), now?.used ?? 0)
    : null;

  const p95 = tile(summary, "p95")?.value;
  const p50 = last(values(line(series, "p50")));
  const p99 = last(values(line(series, "p99")));
  const latency = useMemo(() => latencyOf(series), [series]);
  const on = servers.length ? ` on ${pluralize(servers.length, "server")}` : "";

  return (
    <ChartGrid label="Fleet charts">
      <Chart
        title="Requests across all services"
        value={`${formatValue(requests ? averageRate(requests.points, series) : null, "count")} req/min`}
        sub="2xx/3xx, 4xx and 5xx per minute, every service"
        kind="bars"
        unit="per_min"
        series={statuses}
        deploys={deploys}
        {...at}
      />
      <Chart
        title="CPU by server"
        value={
          fleetCpu != null
            ? `${formatValue(fleetCpu, "percent")} fleet`
            : undefined
        }
        sub={
          busiest[0] && peak != null
            ? `${servers.length > 3 ? `busiest three of ${servers.length}${more ? "+" : ""} servers` : pluralize(servers.length, "server")} · ${busiest[0].label} peaks at ${formatValue(peak, "percent")}`
            : undefined
        }
        kind="line"
        unit="percent"
        max={100}
        series={busiest.length ? busiest : NONE}
        deploys={deploys}
        {...at}
      />
      <Chart
        title="Memory, all servers"
        value={now ? formatValue(now.used, "bytes") : undefined}
        sub={
          now
            ? `of ${formatValue(now.total, "bytes")}${on}${memPeak != null ? ` · peak ${formatValue(memPeak, "bytes")}` : ""}`
            : undefined
        }
        kind="area"
        unit="bytes"
        max={now?.total}
        limit={limit}
        series={memorySeries}
        deploys={deploys}
        {...at}
      />
      <Chart
        title="Response time, all services"
        value={p95 != null ? `${formatValue(p95, "ms")} p95` : undefined}
        sub={
          p50 != null && p99 != null
            ? `latest p50 ${formatValue(p50, "ms")} · p99 ${formatValue(p99, "ms")}`
            : undefined
        }
        kind="line"
        unit="ms"
        series={latency}
        deploys={deploys}
        {...at}
      />
    </ChartGrid>
  );
};
