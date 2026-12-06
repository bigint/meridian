import type { ChartDeploy, ChartSeries } from "@/components/charts/chart";
import type { ChartTone } from "@/components/charts/format";
import type { components } from "@/lib/api/schema";
import { shortId } from "@/lib/uuid";

export type Series = components["schemas"]["HistorySeries"];
export type Summary = components["schemas"]["HistorySummary"];
export type Tile = components["schemas"]["HistoryTile"];
type Line = components["schemas"]["HistoryLine"];
type Point = components["schemas"]["HistoryPoint"];

// Every metric the charts draw, in one read.
export const METRICS = [
  "requests",
  "errors_4xx",
  "errors_5xx",
  "error_rate",
  "p50",
  "p95",
  "p99",
  "cpu",
  "memory",
  "network_rx",
  "network_tx",
  "disk_read",
  "disk_write"
].join(",");

// The figures a series' points hold, gaps left out.
const values = (points: readonly Point[] | undefined): number[] => {
  const out: number[] = [];
  for (const p of points ?? []) {
    const v = p[1];
    if (typeof v === "number" && Number.isFinite(v)) out.push(v);
  }
  return out;
};

export const latest = (points: readonly Point[] | undefined) =>
  values(points).at(-1);
export const average = (points: readonly Point[] | undefined) => {
  const v = values(points);
  return v.length ? v.reduce((a, b) => a + b, 0) / v.length : undefined;
};
export const peak = (points: readonly Point[] | undefined) => {
  const v = values(points);
  return v.length ? Math.max(...v) : undefined;
};

export const lineOf = (data: Series, key: string): Line | undefined =>
  data.series.find((s) => s.key === key);

export const as = (
  line: Line | undefined,
  label: string,
  tone: ChartTone,
  dash = false
): ChartSeries[] =>
  line ? [{ key: line.key, label, tone, dash, points: line.points }] : [];

// A deploy marker, tagged with its number: "#42".
export const marks = (data: Series): ChartDeploy[] =>
  data.deploys.map((d) => ({
    at: d.at,
    label: `#${shortId(d.deployment_id)}`,
    deployment_id: d.deployment_id
  }));

// Requests a minute by class: what isn't a 4xx or a 5xx, the 4xx and the
// 5xx, stacked.
export const requestSeries = (data: Series): ChartSeries[] => {
  const all = lineOf(data, "requests");
  const e4 = lineOf(data, "errors_4xx");
  const e5 = lineOf(data, "errors_5xx");
  if (!all) return [];
  const at = (line: Line | undefined) => {
    const m = new Map<number | null, number>();
    for (const p of line?.points ?? []) m.set(p[0] ?? null, p[1] ?? 0);
    return m;
  };
  const four = at(e4);
  const five = at(e5);
  const rest: Point[] = all.points.map((p) => {
    const t = p[0] ?? null;
    const v = p[1];
    return [
      t,
      v == null
        ? null
        : Math.max(0, v - (four.get(t) ?? 0) - (five.get(t) ?? 0))
    ];
  });
  return [
    { key: "ok", label: "2xx and 3xx", tone: "ok", points: rest },
    ...as(e4, "4xx", "warn"),
    ...as(e5, "5xx", "bad")
  ];
};

// A summary's tile, when there is a summary and it has one.
export const tileOf = (summary: Summary | undefined, key: Tile["key"]) =>
  summary?.tiles.find((t) => t.key === key);
