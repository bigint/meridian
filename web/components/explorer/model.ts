// What the explorer knows about its sources, ranges and rows, apart from
// how it draws them. Times are UTC, like every chart.
import type { QueryResult } from "@/lib/api/queries";
import type { Source } from "./mql";

export type Row = QueryResult["rows"][number];

// A range preset as the URL keeps it (?range=), or a custom one (?from= and
// ?to=). 15 min is the default and leaves the URL bare.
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

// The chips above the result, and what each source's histogram groups by,
// bottom of the stack first.
export const CHIPS: { source: Source; label: string; query: string }[] = [
  { source: "logs", label: "Logs", query: "logs" },
  { source: "build_logs", label: "Build logs", query: "build_logs" },
  { source: "http", label: "HTTP", query: "http" }
];

export const SUGGESTIONS: Record<Source, { label: string; query: string }[]> = {
  logs: [
    { label: "Only errors", query: "logs{level=error}" },
    {
      label: "Warnings and errors",
      query: "logs{(level=warn or level=error)}"
    },
    { label: "Only stderr", query: "logs{stream=stderr}" }
  ],
  build_logs: [{ label: "Only errors", query: "build_logs{level=error}" }],
  http: [
    { label: "Only 5xx", query: "http{status=5xx}" },
    { label: "Only 4xx", query: "http{status=4xx}" },
    { label: "Slower than 1 s", query: "http{duration>=1s}" }
  ]
};

// The groups a source's histogram stacks, in the legend's order, and the
// order they stack from the bottom.
export const GROUPS: Record<Source, string[]> = {
  logs: ["info", "warn", "error", "debug"],
  build_logs: ["info", "warn", "error", "debug"],
  http: ["2xx", "3xx", "4xx", "5xx"]
};
export const STACK: Record<Source, string[]> = {
  logs: ["error", "warn", "info", "debug"],
  build_logs: ["error", "warn", "info", "debug"],
  http: ["5xx", "4xx", "3xx", "2xx"]
};

// A group's colours: its bar and key, its dot, the level word, and the
// message.
type Look = { bar: string; dot: string; word: string; text: string };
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

// A service's badge colour, the same for the same service.
const SERVICE_TONES = [
  "bg-chart-1/15 text-chart-1",
  "bg-chart-2/15 text-chart-2",
  "bg-chart-3/15 text-chart-3",
  "bg-chart-4/15 text-chart-4",
  "bg-info/15 text-info"
];
export const serviceTone = (id: unknown) =>
  SERVICE_TONES[(typeof id === "number" ? id : 0) % SERVICE_TONES.length];

// Reading a row's fields, which the API types loosely.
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

// A row's group: its level, or its status class.
export const groupOf = (row: Row, source: Source): string => {
  if (source === "http") {
    const status = num(row, "status") ?? 0;
    return `${Math.floor(status / 100)}xx`;
  }
  return text(row, "level") || "info";
};

// A request's duration: 38 ms, 1.85 s.
export const duration = (us: number | null): string => {
  if (us == null) return "";
  if (us >= 1_000_000) return `${(us / 1_000_000).toFixed(2)} s`;
  if (us >= 1000) return `${Math.round(us / 1000)} ms`;
  return `${us} µs`;
};

// A duration as a term's value: 2s, 412ms, 250us.
export const durationTerm = (us: number): string => {
  if (us % 1_000_000 === 0) return `${us / 1_000_000}s`;
  if (us % 1000 === 0) return `${us / 1000}ms`;
  return `${us}us`;
};

// The line a row shows: its message, or the request.
export const lineOf = (row: Row, source: Source): string => {
  if (source !== "http") return text(row, "message");
  const query = text(row, "query");
  return `${text(row, "method")} ${text(row, "path")}${query ? `?${query}` : ""} · ${duration(num(row, "duration_us"))}`;
};

const two = (n: number) => String(n).padStart(2, "0");
const MONTHS = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec"
];
const DAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

export const day = (d: Date) => `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]}`;
export const clock = (d: Date) =>
  `${two(d.getUTCHours())}:${two(d.getUTCMinutes())}`;
const weekday = (d: Date) => DAYS[d.getUTCDay()];

// A row's time to the millisecond: 3 Dec 14:29:58.412.
export const stamp = (iso: string): { day: string; clock: string } => {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return { day: "", clock: iso };
  const ms = String(d.getUTCMilliseconds()).padStart(3, "0");
  return {
    day: day(d),
    clock: `${clock(d)}:${two(d.getUTCSeconds())}.${ms}`
  };
};

const sameDay = (a: Date, b: Date) => day(a) === day(b);

// A range in words: 3 Dec, 14:15 – 14:30, or 2 Dec, 14:30 – 3 Dec, 14:30.
export const span = (fromS: number, toS: number): string => {
  const a = new Date(fromS * 1000);
  const b = new Date(toS * 1000);
  return sameDay(a, b)
    ? `${day(a)}, ${clock(a)} – ${clock(b)}`
    : `${day(a)}, ${clock(a)} – ${day(b)}, ${clock(b)}`;
};

// A time as Oldest in range says it: 3 Dec, 14:15:00.
export const moment = (s: number): string => {
  const d = new Date(s * 1000);
  return `${day(d)}, ${clock(d)}:${two(d.getUTCSeconds())}`;
};

// A histogram step: 15 s, 1 min, 2 h 48 min.
export const stepWords = (seconds: number): string => {
  if (seconds < 60) return `${seconds} s`;
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min`;
  const h = Math.floor(minutes / 60);
  const m = minutes % 60;
  if (h >= 24 && m === 0 && h % 24 === 0) return `${h / 24} d`;
  return m ? `${h} h ${m} min` : `${h} h`;
};

// The labels under the histogram, five from its start to its end: clock
// times, the weekday where the day changes, or dates past two days.
export const ticks = (fromS: number, toS: number): string[] => {
  const length = toS - fromS;
  const times = [0, 0.25, 0.5, 0.75, 1].map(
    (f) => new Date((fromS + f * length) * 1000)
  );
  if (length > 2 * 86_400) return times.map(day);
  return times.map((d, i) => {
    const prev = times[i - 1];
    if (length > 6 * 3600 && (i === 0 || (prev && !sameDay(prev, d))))
      return `${weekday(d)} ${clock(d)}`;
    return clock(d);
  });
};

// A datetime-local input's value in UTC, and back.
export const toInput = (s: number): string => {
  const d = new Date(s * 1000);
  return `${d.getUTCFullYear()}-${two(d.getUTCMonth() + 1)}-${two(d.getUTCDate())}T${two(d.getUTCHours())}:${two(d.getUTCMinutes())}`;
};
export const fromInput = (value: string): number | null => {
  const t = Date.parse(`${value}:00Z`);
  return Number.isNaN(t) ? null : Math.floor(t / 1000);
};

// A Unix time in the URL: 2026-12-03T14:00:00Z; and back.
export const toParam = (s: number) =>
  new Date(s * 1000).toISOString().replace(".000Z", "Z");
export const fromParam = (value: string | null): number | null => {
  if (!value) return null;
  const t = Date.parse(value);
  return Number.isNaN(t) ? null : Math.floor(t / 1000);
};
