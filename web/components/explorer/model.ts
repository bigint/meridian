import { formatMs } from "@/components/charts/format";
import type { QueryBucket, QueryHistogram, QueryResult } from "@/lib/api/types";
import {
  clock,
  clockMs,
  clockSeconds,
  dayKey,
  sameDay,
  shortDate,
  weekday
} from "@/lib/time";
import type { Source } from "./filters";

export type Row = QueryResult["rows"][number];

export type RangeKey = "15m" | "1h" | "6h" | "24h" | "7d" | "30d" | "custom";

export const RANGES: { key: RangeKey; label: string; seconds: number }[] = [
  { key: "15m", label: "15 min", seconds: 900 },
  { key: "1h", label: "1 hour", seconds: 3600 },
  { key: "6h", label: "6 hours", seconds: 21_600 },
  { key: "24h", label: "24 hours", seconds: 86_400 },
  { key: "7d", label: "7 days", seconds: 604_800 },
  { key: "30d", label: "30 days", seconds: 2_592_000 },
  { key: "custom", label: "Custom", seconds: 0 }
];

export const DEFAULT_RANGE: RangeKey = "15m";

export const isRangeKey = (v: unknown): v is RangeKey =>
  RANGES.some((r) => r.key === v);

const FIRST = { key: "15m" as RangeKey, label: "15 min", seconds: 900 };
export const rangeOf = (key: RangeKey) =>
  RANGES.find((r) => r.key === key) ?? FIRST;

export const bucketTotal = (b: QueryBucket): number =>
  Object.values(b.counts).reduce((sum, n) => sum + n, 0);

export const histogramTotal = (h: QueryHistogram): number =>
  h.buckets.reduce((sum, b) => sum + bucketTotal(b), 0);

export const GROUPS: Record<Source, string[]> = {
  logs: ["info", "warn", "error", "debug"],
  http: ["2xx", "3xx", "4xx", "5xx"]
};
export const STACK: Record<Source, string[]> = {
  logs: ["error", "warn", "info", "debug"],
  http: ["5xx", "4xx", "3xx", "2xx"]
};

type Look = {
  bar: string;
  dot: string;
  word: string;
  text: string;
};
const INFO: Look = {
  bar: "text-chart-1",
  dot: "bg-chart-1",
  word: "text-ink-muted",
  text: "text-ink"
};
const LOOKS: Record<string, Look> = {
  debug: {
    bar: "text-mute opacity-55",
    dot: "bg-mute",
    word: "text-ink-faint",
    text: "text-ink-muted"
  },
  info: INFO,
  warn: {
    bar: "text-warn",
    dot: "bg-warn",
    word: "text-warn",
    text: "text-warn"
  },
  error: { bar: "text-bad", dot: "bg-bad", word: "text-bad", text: "text-bad" },
  "2xx": { bar: "text-ok", dot: "bg-ok", word: "text-ok", text: "text-ink" },
  "3xx": {
    bar: "text-chart-1",
    dot: "bg-chart-1",
    word: "text-ink-muted",
    text: "text-ink"
  },
  "4xx": {
    bar: "text-warn",
    dot: "bg-warn",
    word: "text-warn",
    text: "text-ink"
  },
  "5xx": { bar: "text-bad", dot: "bg-bad", word: "text-bad", text: "text-bad" }
};
export const lookOf = (group: string): Look => LOOKS[group] ?? INFO;

const SERVICE_TONES = [
  "bg-chart-1/15 text-chart-1",
  "bg-chart-2/15 text-chart-2",
  "bg-chart-3/15 text-chart-3",
  "bg-chart-4/15 text-chart-4",
  "bg-info/15 text-info"
];
// A v7 id leads with its time, so the tone comes from its random tail.
export const serviceTone = (id: unknown) =>
  SERVICE_TONES[
    (typeof id === "string" ? Number.parseInt(id.slice(-4), 16) || 0 : 0) %
      SERVICE_TONES.length
  ];

export const text = (row: Row, key: string): string => {
  const v = row[key];
  return typeof v === "string" ? v : typeof v === "number" ? String(v) : "";
};
export const num = (row: Row, key: string): number | null => {
  const v = row[key];
  return typeof v === "number" && Number.isFinite(v) ? v : null;
};
export const attributesOf = (row: Row): Record<string, string> => {
  const v = row.attributes;
  if (!v || typeof v !== "object" || Array.isArray(v)) return {};
  return Object.fromEntries(
    Object.entries(v as Record<string, unknown>).map(([k, x]) => [
      k,
      typeof x === "string" ? x : JSON.stringify(x)
    ])
  );
};

export const groupOf = (row: Row, source: Source): string => {
  if (source === "http") {
    const status = num(row, "status") ?? 0;
    return `${Math.floor(status / 100)}xx`;
  }
  return text(row, "level") || "info";
};

export const lineOf = (row: Row, source: Source): string => {
  if (source !== "http") return text(row, "message");
  const query = text(row, "query");
  const us = num(row, "duration_us");
  return `${text(row, "method")} ${text(row, "path")}${query ? `?${query}` : ""} · ${us == null ? "" : formatMs(us / 1000)}`;
};

export const stamp = (iso: string): { day: string; clock: string } => {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return { day: "", clock: iso };
  return { day: shortDate(d), clock: clockMs(d) };
};

export const span = (fromS: number, toS: number): string => {
  const a = new Date(fromS * 1000);
  const b = new Date(toS * 1000);
  return sameDay(a, b)
    ? `${shortDate(a)}, ${clock(a)} – ${clock(b)}`
    : `${shortDate(a)}, ${clock(a)} – ${shortDate(b)}, ${clock(b)}`;
};

export const moment = (s: number): string => {
  const d = new Date(s * 1000);
  return `${shortDate(d)}, ${clockSeconds(d)}`;
};

export const stepWords = (seconds: number): string => {
  if (seconds < 60) return `${seconds} s`;
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min`;
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  if (h >= 24 && m === 0 && h % 24 === 0) return `${h / 24} d`;
  return m ? `${h} h ${m} min` : `${h} h`;
};

export const ticks = (fromS: number, toS: number): string[] => {
  const length = toS - fromS;
  const times = [0, 0.25, 0.5, 0.75, 1].map(
    (f) => new Date((fromS + f * length) * 1000)
  );
  if (length > 2 * 86_400) return times.map((d) => shortDate(d));
  return times.map((d, i) => {
    const prev = times[i - 1];
    if (length > 6 * 3600 && (i === 0 || (prev && !sameDay(prev, d))))
      return `${weekday(d)} ${clock(d)}`;
    return clock(d);
  });
};

export const toInput = (s: number): string => {
  const d = new Date(s * 1000);
  return `${dayKey(d)}T${clock(d)}`;
};
export const fromInput = (value: string): number | null => {
  const t = Date.parse(`${value}:00Z`);
  return Number.isNaN(t) ? null : Math.floor(t / 1000);
};

export const toParam = (s: number) =>
  new Date(s * 1000).toISOString().replace(".000Z", "Z");
export const fromParam = (value: string | null): number | null => {
  if (!value) return null;
  const t = Date.parse(value);
  return Number.isNaN(t) ? null : Math.floor(t / 1000);
};
