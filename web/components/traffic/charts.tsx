import type { UseQueryResult } from "@tanstack/react-query";
import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import { countOf, mean } from "@/components/charts/history";
import { HistoryState } from "@/components/charts/history-state";
import { ChartGrid } from "@/components/charts/stat-tile";
import { averagePerMinute, windowOf } from "@/components/service/window";
import { divide, type Series } from "./series";

type Read = UseQueryResult<Series>;

const STATUS_TONE: Record<string, ChartSeries["tone"]> = {
  "2xx": "green",
  "3xx": "blue",
  "4xx": "warn",
  "5xx": "bad"
};

const LATENCY_TONE: Record<string, ChartSeries["tone"]> = {
  p50: "green",
  p95: "warn",
  p99: "bad"
};

const StatusChart = ({ data, range }: { data: Series; range: Range }) => {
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
  data: Series;
  range: Range;
  p95: number | null;
}) => {
  const series = useMemo(
    (): ChartSeries[] =>
      data.series.map((l) => ({
        ...l,
        tone: LATENCY_TONE[l.metric] ?? "mute"
      })),
    [data]
  );
  return (
    <Chart
      title="Response time"
      value={`${formatValue(p95, "ms")} p95`}
      head={data.series.find((l) => l.metric === "p95")?.key}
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

const ServiceChart = ({ data, range }: { data: Series; range: Range }) => {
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
        }))
        .sort((a, b) => (b.rate ?? 0) - (a.rate ?? 0)),
    [data, range]
  );
  const series = useMemo(() => data.series.slice(0, 4), [data]);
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
      series={series}
    />
  );
};

const BandwidthChart = ({ data, range }: { data: Series; range: Range }) => {
  const lines = useMemo(
    () =>
      data.series.map((l) => ({
        ...l,
        unit: "bytes/s",
        label: "Out",
        points: divide(l.points, data.step)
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
    <ChartGrid label="Traffic charts">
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
