"use client";

import type { UseQueryResult } from "@tanstack/react-query";
import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { ChartGrid } from "@/components/charts/stat-tile";
import { NoValue } from "@/components/ui/text";
import { averageRate, divide, mean, type Series } from "./series";

type Read = UseQueryResult<Series>;

const STATUS_TONE: Record<string, ChartSeries["tone"]> = {
  "2xx": "ok",
  "3xx": "faint",
  "4xx": "warn",
  "5xx": "bad"
};

const LATENCY_TONE: Record<
  string,
  { tone: ChartSeries["tone"]; dash?: boolean }
> = {
  p50: { tone: "2" },
  p95: { tone: "1" },
  p99: { tone: "3", dash: true }
};

// Each chart works out its lines once per answer (useMemo), so the chart's
// own drawing, which is keyed on them, isn't done again on every render.

const StatusChart = ({ data, range }: { data: Series; range: Range }) => {
  const rate = useMemo(
    () =>
      data.series.reduce((n, l) => n + (averageRate(l.points, data) ?? 0), 0),
    [data]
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
      title="Requests by status"
      value={`${formatValue(rate, "per_min")} avg`}
      sub="2xx, 3xx, 4xx and 5xx per minute"
      kind="bars"
      unit="per_min"
      range={range}
      from={data.from}
      to={data.to}
      deploys={data.deploys}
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
        ...(LATENCY_TONE[l.metric] ?? { tone: "mute" })
      })),
    [data]
  );
  return (
    <Chart
      title="Response time"
      value={`${formatValue(p95, "ms")} p95`}
      sub="p50, p95 and p99 per step"
      kind="line"
      unit="ms"
      range={range}
      from={data.from}
      to={data.to}
      deploys={data.deploys}
      series={series}
    />
  );
};

const ServiceChart = ({ data, range }: { data: Series; range: Range }) => {
  const ranked = useMemo(
    () =>
      data.series
        .filter((l) => l.group !== "other")
        .map((l) => ({ l, rate: averageRate(l.points, data) }))
        .sort((a, b) => (b.rate ?? 0) - (a.rate ?? 0)),
    [data]
  );
  const series = useMemo(() => data.series.slice(0, 4), [data]);
  const top = ranked[0];
  return (
    <Chart
      title="Requests by service"
      value={
        top ? (
          `${top.l.label} ${formatValue(top.rate, "per_min")} avg`
        ) : (
          <NoValue />
        )
      }
      sub={
        ranked
          .slice(1, 4)
          .map((r) => `${r.l.label} ${formatValue(r.rate, "per_min")}`)
          .join(" · ") || undefined
      }
      kind="line"
      unit="per_min"
      range={range}
      from={data.from}
      to={data.to}
      deploys={data.deploys}
      series={series}
    />
  );
};

const BandwidthChart = ({ data, range }: { data: Series; range: Range }) => {
  const lines = useMemo(
    () =>
      data.series.map((l) => ({
        ...l,
        unit: "bytes_per_s",
        label: "Out",
        points: divide(l.points, data.step)
      })),
    [data]
  );
  return (
    <Chart
      title="Bandwidth"
      value={`${formatValue(lines[0] ? mean(lines[0].points) : null, "bytes_per_s")} out`}
      sub="bytes the proxy sent to clients, per second"
      kind="area"
      unit="bytes_per_s"
      range={range}
      from={data.from}
      to={data.to}
      deploys={data.deploys}
      series={lines}
    />
  );
};

// The four charts: requests by status, response time, requests by service
// and bandwidth. Each reads its own history query.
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
  // Left out when the page is narrowed to one service.
  service: Read | null;
  egress: Read;
  // The range's p95 from the summary, so it matches the tile.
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
      {service && (
        <HistoryState query={service}>
          {(data) => <ServiceChart data={data} range={range} />}
        </HistoryState>
      )}
      <HistoryState query={egress}>
        {(data) => <BandwidthChart data={data} range={range} />}
      </HistoryState>
    </ChartGrid>
  );
};
