import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import {
  countOf,
  type HistorySeries,
  type HistorySummary,
  latencySeries,
  latest,
  lineOf,
  mean,
  peak,
  statusSeries,
  tileOf,
  values
} from "@/components/charts/history";
import { ChartGrid } from "@/components/charts/stat-tile";
import { averagePerMinute, windowOf } from "@/components/service/window";
import { pluralize } from "@/lib/text";
import { fleetNow } from "./figures";
import { useFleetHour } from "./fleet-now";

const NONE: ChartSeries[] = [];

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

  // The charts' inputs are kept between renders, so a chart redraws only
  // when its data changes.
  const requests = lineOf(series, "requests");
  const statuses = useMemo(() => statusSeries(series), [series]);

  const servers = useMemo(
    () => (byServer?.series ?? []).filter((s) => s.group !== "other"),
    [byServer]
  );
  const more = (byServer?.series ?? []).length > servers.length;
  const busiest = useMemo(() => servers.slice(0, 3), [servers]);
  const busiestPeak = peak(busiest[0]?.points);
  const fleetCpu = mean(lineOf(series, "cpu_percent")?.points);

  const memory = lineOf(series, "memory");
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
  const memPeak = values(memory?.points).length
    ? Math.max(...values(memory?.points), now?.used ?? 0)
    : null;

  const p95 = tileOf(summary, "p95")?.value;
  const p50 = latest(lineOf(series, "p50")?.points);
  const p99 = latest(lineOf(series, "p99")?.points);
  const latency = useMemo(() => latencySeries(series), [series]);
  const on = servers.length ? ` on ${pluralize(servers.length, "server")}` : "";

  return (
    <ChartGrid label="Fleet charts" pairs>
      <Chart
        title="Requests across all services"
        value={`${formatValue(requests ? averagePerMinute(countOf(requests.points, series.step), windowOf(range, series)) : null, "count")} req/min`}
        sub="2xx/3xx, 4xx and 5xx per minute, every service"
        kind="bars"
        unit="req/min"
        series={statuses}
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
          busiest[0] && busiestPeak != null
            ? `${servers.length > 3 ? `busiest three of ${servers.length}${more ? "+" : ""} servers` : pluralize(servers.length, "server")} · ${busiest[0].label} peaks at ${formatValue(busiestPeak, "percent")}`
            : undefined
        }
        kind="line"
        unit="percent"
        max={100}
        series={busiest.length ? busiest : NONE}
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
        {...at}
      />
    </ChartGrid>
  );
};
