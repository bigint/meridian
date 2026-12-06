// Reading the history endpoints' answers: a line or a tile by its key, the
// figures a line's points hold, and the lines the charts draw from them.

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

// An answer's line by its key: the metric ("cpu"), or with by the metric and
// its group ("cpu:<server id>").
export const lineOf = (
  data: HistorySeries | undefined,
  key: string
): HistoryLine | undefined => data?.series.find((l) => l.key === key);

// A summary's tile, when there is a summary and it has one.
export const tileOf = (
  summary: HistorySummary | undefined,
  key: HistoryTile["key"]
): HistoryTile | undefined => summary?.tiles.find((t) => t.key === key);

// Which way a tile's change is good: more requests, fewer errors and a
// faster p95; the rest is neither.
const BETTER: Record<HistoryTile["key"], Better> = {
  requests: "up",
  error_rate: "down",
  p95: "down",
  cpu: "none",
  memory: "none",
  egress: "none"
};

// The units whose change reads in their own terms ("+12 ms", "+0.2 pt");
// the rest read as a share of the figure before ("+11%").
const ABSOLUTE: ReadonlySet<Unit> = new Set([
  "percent",
  "ms",
  "bytes",
  "cores"
]);

// How far a tile's figure moved against the range before.
export const change = (tile: HistoryTile | undefined): Delta | undefined =>
  tile &&
  deltaOf(tile.value, tile.previous, {
    unit: tile.unit,
    better: BETTER[tile.key],
    relative: !ABSOLUTE.has(tile.unit)
  });

// The values points hold, oldest first, gaps left out.
export const values = (points: readonly HistoryPoint[] | undefined) =>
  (points ?? [])
    .map((p) => p[1])
    .filter((v): v is number => typeof v === "number" && Number.isFinite(v));

// The mean of the values points hold; null without any.
export const mean = (points: readonly HistoryPoint[] | undefined) => {
  const v = values(points);
  return v.length ? v.reduce((a, b) => a + b, 0) / v.length : null;
};

// The newest value points hold; null without any.
export const latest = (points: readonly HistoryPoint[] | undefined) =>
  values(points).at(-1) ?? null;

// The highest value points hold; null without any.
export const peak = (points: readonly HistoryPoint[] | undefined) => {
  const v = values(points);
  return v.length ? Math.max(...v) : null;
};

// The requests a requests line holds: each step's rate a minute times the
// minutes it ran (the newest step is still running). step is in seconds;
// null when the line holds none. averagePerMinute (service/window.tsx)
// makes it the range's avg/min.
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

// A line as a chart draws it, with a label and a tone of its own; nothing
// without the line.
export const as = (
  line: HistoryLine | undefined,
  label: string,
  tone: ChartTone,
  dash = false
): ChartSeries[] =>
  line ? [{ key: line.key, label, tone, dash, points: line.points }] : [];

// Requests a minute by class, stacked: 2xx/3xx (every request less the 4xx
// and 5xx; the rollup keeps only those two classes), then 4xx and 5xx.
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

// The latency lines: p50, p95 and a dashed p99.
export const latencySeries = (data: HistorySeries): ChartSeries[] => [
  ...as(lineOf(data, "p50"), "p50", "2"),
  ...as(lineOf(data, "p95"), "p95", "1"),
  ...as(lineOf(data, "p99"), "p99", "3", true)
];
