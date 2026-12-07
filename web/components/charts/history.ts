import type { components } from "@/lib/api/schema";
import type { ChartSeries } from "./chart";
import {
  type Better,
  type ChartTone,
  type Delta,
  deltaOf,
  type Unit
} from "./format";

export type HistorySeries = components["schemas"]["HistorySeries"];
export type HistoryLine = components["schemas"]["HistoryLine"];
export type HistorySummary = components["schemas"]["HistorySummary"];
export type HistoryTile = components["schemas"]["HistoryTile"];
export type HistoryPoint = components["schemas"]["HistoryPoint"];

export const lineOf = (
  data: HistorySeries | undefined,
  key: string
): HistoryLine | undefined => data?.series.find((l) => l.key === key);

export const tileOf = (
  summary: HistorySummary | undefined,
  key: HistoryTile["key"]
): HistoryTile | undefined => summary?.tiles.find((t) => t.key === key);

const BETTER: Record<HistoryTile["key"], Better> = {
  requests: "up",
  error_rate: "down",
  p95: "down",
  cpu: "none",
  memory: "none",
  egress: "none"
};

const ABSOLUTE: ReadonlySet<Unit> = new Set([
  "percent",
  "ms",
  "bytes",
  "cores"
]);

export const change = (tile: HistoryTile | undefined): Delta | undefined =>
  tile &&
  deltaOf(tile.value, tile.previous, {
    unit: tile.unit,
    better: BETTER[tile.key],
    relative: !ABSOLUTE.has(tile.unit)
  });

export const values = (points: readonly HistoryPoint[] | undefined) =>
  (points ?? [])
    .map((p) => p[1])
    .filter((v): v is number => typeof v === "number" && Number.isFinite(v));

export const mean = (points: readonly HistoryPoint[] | undefined) => {
  const v = values(points);
  return v.length ? v.reduce((a, b) => a + b, 0) / v.length : null;
};

export const latest = (points: readonly HistoryPoint[] | undefined) =>
  values(points).at(-1) ?? null;

export const peak = (points: readonly HistoryPoint[] | undefined) => {
  const v = values(points);
  return v.length ? Math.max(...v) : null;
};

// Rate a minute times the minutes each step ran; the newest step is still running.
export const countOf = (
  points: readonly HistoryPoint[],
  step: number
): number | null => {
  const now = Date.now() / 1000;
  let count: number | null = null;
  for (const [t, v] of points) {
    if (t == null || v == null) continue;
    count = (count ?? 0) + (v * Math.min(step, Math.max(now - t, 1))) / 60;
  }
  return count;
};

export const as = (
  line: HistoryLine | undefined,
  label: string,
  tone: ChartTone,
  dash = false
): ChartSeries[] =>
  line ? [{ key: line.key, label, tone, dash, points: line.points }] : [];

// 2xx/3xx is the total less 4xx and 5xx: the rollup keeps only those two classes.
export const statusSeries = (data: HistorySeries): ChartSeries[] => {
  const all = lineOf(data, "requests");
  const e4 = lineOf(data, "errors_4xx");
  const e5 = lineOf(data, "errors_5xx");
  if (!all) return [];
  const at = (line: HistoryLine | undefined) =>
    new Map((line?.points ?? []).map((p) => [p[0] ?? null, p[1] ?? 0]));
  const four = at(e4);
  const five = at(e5);
  const rest: HistoryPoint[] = all.points.map(([t = null, v]) => [
    t,
    v == null ? null : Math.max(0, v - (four.get(t) ?? 0) - (five.get(t) ?? 0))
  ]);
  return [
    { key: "ok", label: "2xx/3xx", tone: "ok", points: rest },
    ...as(e4, "4xx", "warn"),
    ...as(e5, "5xx", "bad")
  ];
};

export const latencySeries = (data: HistorySeries): ChartSeries[] => [
  ...as(lineOf(data, "p50"), "p50", "2"),
  ...as(lineOf(data, "p95"), "p95", "1"),
  ...as(lineOf(data, "p99"), "p99", "3", true)
];
