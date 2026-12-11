import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import {
  countOf,
  type HistorySeries,
  type HistorySummary,
  latencySeries,
  lineOf,
  mean,
  statusSeries,
  tileOf
} from "@/components/charts/history";
import { ChartGrid } from "@/components/charts/stat-tile";
import { counts } from "@/components/service/metric-series";
import { averagePerMinute, windowOf } from "@/components/service/window";
import { fleetNow } from "./figures";
import { useFleetHourRead } from "./fleet-now";

const NONE: ChartSeries[] = [];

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

  const requests = lineOf(series, "requests");
  const statuses = useMemo(() => statusSeries(series), [series]);

  const servers = useMemo(
    () => (byServer?.series ?? []).filter((s) => s.group !== "other"),
    [byServer]
  );
  const busiest = useMemo(() => servers.slice(0, 3), [servers]);
  const fleetCpu = mean(lineOf(series, "cpu_percent")?.points);

  const memory = lineOf(series, "memory");
  const memorySeries = useMemo(
    (): ChartSeries[] => (memory ? [{ ...memory, tone: "green" }] : NONE),
    [memory]
  );
  const now = fleetNow(useFleetHourRead().data)?.memory;
  const total = now?.total;
  const limit = useMemo(
    () => (total != null ? { value: total * 0.9, label: "90%" } : undefined),
    [total]
  );
  const p95 = tileOf(summary, "p95")?.value;
  const latency = useMemo(() => latencySeries(series), [series]);

  return (
    <ChartGrid label="Fleet charts" count={4}>
      <Chart
        title="Requests"
        value={`${formatValue(requests ? averagePerMinute(countOf(requests.points, series.step), windowOf(range, series)) : null, "req/min")} avg`}
        legend={counts(series).legend}
        kind="bars"
        unit="req/min"
        series={statuses}
        {...at}
      />
      <Chart
        title="Response time"
        value={p95 != null ? `${formatValue(p95, "ms")} p95` : undefined}
        head={latency.find((s) => s.label === "p95")?.key}
        suffix=" p95"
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
        peers
        kind="line"
        unit="percent"
        max={100}
        series={busiest.length ? busiest : NONE}
        {...at}
      />
      <Chart
        title="Memory"
        value={
          now
            ? `${formatValue(now.used, "bytes")} of ${formatValue(now.total, "bytes")}`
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
