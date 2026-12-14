import type { UseQueryResult } from "@tanstack/react-query";
import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import { countOf, latencySeries, mean } from "@/components/charts/history";
import { HistoryState } from "@/components/charts/history-state";
import { ChartGrid } from "@/components/charts/stat-tile";
import { averagePerMinute, windowOf } from "@/components/service/window";
import type { HistoryPoint, HistorySeries } from "@/lib/api/types";

type Read = UseQueryResult<HistorySeries>;

const STATUS_TONE: Record<string, ChartSeries["tone"]> = {
  "2xx": "green",
  "3xx": "blue",
  "4xx": "warn",
  "5xx": "bad"
};

const StatusChart = ({
  data,
  range
}: {
  data: HistorySeries;
  range: Range;
}) => {
  const rate = useMemo(
    () =>
      averagePerMinute(
        data.series.reduce(
          (n, l) => n + (countOf(l.points, data.step) ?? 0),
          0
        ),
        windowOf(range, data)
      ),
    [data, range]
  );
  const series = useMemo(
    (): ChartSeries[] =>
      data.series.map((l) => ({
        ...l,
        tone: STATUS_TONE[l.group ?? ""] ?? "mute"
      })),
    [data]
  );
  return (
    <Chart
      title="Requests"
      value={`${formatValue(rate, "req/min")} avg`}
      legend={Object.fromEntries(
        data.series.map((l) => [
          l.key,
          formatValue(countOf(l.points, data.step), "count")
        ])
      )}
      kind="bars"
      unit="req/min"
      range={range}
      from={data.from}
      to={data.to}
      series={series}
    />
  );
};

const LatencyChart = ({
  data,
  range,
  p95
}: {
  data: HistorySeries;
  range: Range;
  p95: number | null;
}) => {
  const series = useMemo(() => latencySeries(data), [data]);
  return (
    <Chart
      title="Response time"
      value={`${formatValue(p95, "ms")} p95`}
      head="p95"
      suffix=" p95"
      kind="line"
      unit="ms"
      range={range}
      from={data.from}
      to={data.to}
      series={series}
    />
  );
};

const ServiceChart = ({
  data,
  range
}: {
  data: HistorySeries;
  range: Range;
}) => {
  const ranked = useMemo(
    () =>
      data.series
        .filter((l) => l.group !== "other")
        .map((l) => ({
          l,
          rate: averagePerMinute(
            countOf(l.points, data.step),
            windowOf(range, data)
          )
        })),
    [data, range]
  );
  const total = ranked.length
    ? ranked.reduce((n, r) => n + (r.rate ?? 0), 0)
    : null;
  const legend = Object.fromEntries(
    ranked.map((r) => [r.l.key, `${formatValue(r.rate, "req/min")} avg`])
  );
  return (
    <Chart
      title="Requests by service"
      value={total != null ? `${formatValue(total, "req/min")} avg` : undefined}
      legend={legend}
      peers
      kind="line"
      unit="req/min"
      range={range}
      from={data.from}
      to={data.to}
      series={data.series}
    />
  );
};

const BandwidthChart = ({
  data,
  range
}: {
  data: HistorySeries;
  range: Range;
}) => {
  const lines = useMemo(
    () =>
      data.series.map((l) => ({
        ...l,
        label: "Out",
        points: l.points.map(
          ([t, v]): HistoryPoint => [t, v == null ? null : v / data.step]
        )
      })),
    [data]
  );
  return (
    <Chart
      title="Bandwidth"
      value={`${formatValue(lines[0] ? mean(lines[0].points) : null, "bytes/s")} avg`}
      kind="area"
      unit="bytes/s"
      range={range}
      from={data.from}
      to={data.to}
      series={lines}
    />
  );
};

export const TrafficCharts = ({
  range,
  status,
  latency,
  service,
  egress,
  p95
}: {
  range: Range;
  status: Read;
  latency: Read;
  service: Read;
  egress: Read;
  // From the summary so it matches the tile.
  p95: number | null;
}) => {
  return (
    <ChartGrid label="Traffic charts" count={4}>
      <HistoryState query={status}>
        {(data) => <StatusChart data={data} range={range} />}
      </HistoryState>
      <HistoryState query={latency}>
        {(data) => <LatencyChart data={data} range={range} p95={p95} />}
      </HistoryState>
      <HistoryState query={service}>
        {(data) => <ServiceChart data={data} range={range} />}
      </HistoryState>
      <HistoryState query={egress}>
        {(data) => <BandwidthChart data={data} range={range} />}
      </HistoryState>
    </ChartGrid>
  );
};
