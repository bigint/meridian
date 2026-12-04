// The chart kit's numbers, times and tones: pure, shared by every chart,
// tile, meter and bar in components/charts/, and the one home of the app's
// figure formatters (bytes, rates, deltas).

import {
  clock,
  clockUtc,
  SHORT_WEEKDAYS,
  sameDay,
  shortDate
} from "@/lib/time";

// A history range, as the history endpoints take it.
export type Range = "1h" | "6h" | "24h" | "7d" | "30d";
export const RANGES: Range[] = ["1h", "6h", "24h", "7d", "30d"];

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

export const RANGE_MS: Record<Range, number> = {
  "1h": HOUR,
  "6h": 6 * HOUR,
  "24h": DAY,
  "7d": 7 * DAY,
  "30d": 30 * DAY
};

// What a range shows, for the line beside the range picker. The steps are
// the ones the history endpoints answer with.
export const RANGE_NOTE: Record<Range, string> = {
  "1h": "Last hour, one point every 30 s",
  "6h": "Last 6 hours, one point every 3 min",
  "24h": "Last 24 hours, one point every 12 min",
  "7d": "Last 7 days, hourly",
  "30d": "Last 30 days, one point every 6 hours"
};

// A range in words, for labels: "CPU, last 24 hours".
export const RANGE_WORDS: Record<Range, string> = {
  "1h": "last hour",
  "6h": "last 6 hours",
  "24h": "last 24 hours",
  "7d": "last 7 days",
  "30d": "last 30 days"
};

export const isRange = (value: unknown): value is Range => {
  return typeof value === "string" && (RANGES as string[]).includes(value);
};

// The unit a series is in. The history endpoints name them cores, percent,
// bytes, bytes/s, req/min, load, ms and count, and those pass straight in;
// bytes_per_s and per_min are the kit's older names for the same two.
export type Unit =
  | "cores"
  | "percent"
  | "bytes"
  | "bytes/s"
  | "bytes_per_s"
  | "req/min"
  | "per_min"
  | "load"
  | "ms"
  | "count";

// A series' colour. 1 to 4 are the chart hues (indigo, teal, amber, rose);
// ok, warn and bad are the states (2xx, 4xx, 5xx); mute, faint and line are
// the quiet greys for "other" parts.
export type ChartTone =
  | "1"
  | "2"
  | "3"
  | "4"
  | "ok"
  | "warn"
  | "bad"
  | "mute"
  | "faint"
  | "line";

// An error rate's tone (a percentage, 0 to 100), at the thresholds the
// Errors badges use: quiet below 1%, warning from 1%, bad from 2%.
export const errorTone = (rate: number | null | undefined): ChartTone =>
  rate == null || rate < 1 ? "mute" : rate < 2 ? "warn" : "bad";

// The tone of the nth series when none is given.
export const toneAt = (index: number): ChartTone =>
  (["1", "2", "3", "4"] as const)[index % 4] ?? "1";

// A tone as text colour: SVG strokes and fills use currentColor.
export const toneText: Record<ChartTone, string> = {
  "1": "text-chart-1",
  "2": "text-chart-2",
  "3": "text-chart-3",
  "4": "text-chart-4",
  ok: "text-ok",
  warn: "text-warn",
  bad: "text-bad",
  mute: "text-mute",
  faint: "text-ink-faint",
  line: "text-line-strong"
};

// A tone as a fill: meters, stacked bars and legend keys.
export const toneBg: Record<ChartTone, string> = {
  "1": "bg-chart-1",
  "2": "bg-chart-2",
  "3": "bg-chart-3",
  "4": "bg-chart-4",
  ok: "bg-ok",
  warn: "bg-warn",
  bad: "bg-bad",
  mute: "bg-mute",
  faint: "bg-ink-faint",
  line: "bg-line-strong"
};

// Drops trailing zeros: "2.10" → "2.1", "1.0" → "1".
const trim = (text: string): string => {
  return text.includes(".") ? text.replace(/\.?0+$/, "") : text;
};

// Two decimals under 10, one under 100, none above: 1.24, 16.8, 412.
const fixed = (n: number): string => {
  const a = Math.abs(n);
  return trim(n.toFixed(a < 10 ? 2 : a < 100 ? 1 : 0));
};

const SUFFIXES = ["", "k", "M", "B"];

// Counts: 640, 9.4k, 1.24k, 412k, 1.06M. A value that rounds up to 1000
// moves to the next suffix: 999,999 is 1M, not 1000k.
const compact = (v: number): string => {
  let n = v;
  let i = 0;
  while (i < SUFFIXES.length - 1 && Math.abs(n) >= 1000) {
    n /= 1000;
    i++;
  }
  let text =
    i > 0
      ? fixed(n)
      : Math.abs(n) < 10
        ? trim(n.toFixed(1))
        : `${Math.round(n)}`;
  if (Math.abs(Number(text)) >= 1000 && i < SUFFIXES.length - 1) {
    i++;
    text = fixed(n / 1000);
  }
  return `${text}${SUFFIXES[i]}`;
};

const BYTE_UNITS = ["B", "KB", "MB", "GB", "TB", "PB"];

// The binary step a byte count reads in: 0 for B, 1 for KB, and so on. The
// same units as the live numbers (lib/live-stats.ts).
const byteStep = (v: number): number => {
  let step = 0;
  let a = Math.abs(v);
  while (a >= 1024 && step < BYTE_UNITS.length - 1) {
    a /= 1024;
    step++;
  }
  return step;
};

// 412 MB, 18.4 GB, 3.1 MB.
const bytes = (v: number, whole: boolean): string => {
  const step = byteStep(v);
  const n = v / 1024 ** step;
  const text =
    step === 0 || whole || Math.abs(n) >= 100
      ? String(Math.round(n))
      : trim(n.toFixed(1));
  return `${text} ${BYTE_UNITS[step]}`;
};

// formatBytes is a byte count in binary units: "512 B", "3.4 MB", "412 MB".
export const formatBytes = (v: number): string => {
  return bytes(v, false);
};

// 0.42%, 4.2%, 19%, 99.98%.
const percent = (v: number): string => {
  const a = Math.abs(v);
  if (a === 0) return "0%";
  if (a < 1) return `${trim(v.toFixed(2))}%`;
  if (a < 10) return `${trim(v.toFixed(1))}%`;
  if (a >= 99 && a < 100) return `${trim(v.toFixed(2))}%`;
  return `${Math.round(v)}%`;
};

// 41 ms, 1.8 s.
const ms = (v: number): string => {
  return Math.abs(v) >= 1000
    ? `${trim((v / 1000).toFixed(1))} s`
    : `${Math.round(v)} ms`;
};

// formatValue is a figure as a tile, readout or chart heading shows it, or a
// dash when there is none.
export const formatValue = (
  v: number | null | undefined,
  unit: Unit
): string => {
  if (v == null || !Number.isFinite(v)) return "—";
  switch (unit) {
    case "cores":
      return `${fixed(v)} ${v === 1 ? "core" : "cores"}`;
    case "percent":
      return percent(v);
    case "bytes":
      return bytes(v, false);
    case "bytes/s":
    case "bytes_per_s":
      return `${bytes(v, false)}/s`;
    case "req/min":
    case "per_min":
      return `${compact(v)}/min`;
    case "load":
      return fixed(v);
    case "ms":
      return ms(v);
    case "count":
      return compact(v);
  }
};

// A tick's number: three significant figures, whole from 100 up. The ticks
// are a round top (niceMax) and its half, so a small scale still reads
// apart: 0.012 and 0.006, not 0.01 twice.
const tickNumber = (v: number): string => {
  return Math.abs(v) >= 100
    ? String(Math.round(v))
    : String(Number(v.toPrecision(3)));
};

// formatAxis is a y-axis tick: shorter than formatValue, whole numbers where
// it can, and as many decimals as a small scale needs.
export const formatAxis = (v: number, unit: Unit): string => {
  if (v === 0) return "0";
  switch (unit) {
    case "cores":
    case "load":
      return tickNumber(v);
    case "percent":
      return `${tickNumber(v)}%`;
    case "bytes":
      return bytes(v, true);
    case "bytes/s":
    case "bytes_per_s":
      return `${bytes(v, true)}/s`;
    case "ms":
      return ms(v);
    case "req/min":
    case "per_min":
    case "count":
      return Math.abs(v) < 1000 ? tickNumber(v) : compact(v);
  }
};

const NICE = [1, 1.2, 1.5, 2, 2.5, 3, 4, 5, 6, 8, 10];

// niceMax is the top of a scale that holds peak: a round number, so the
// ticks at the top and half way read cleanly. Bytes round in binary steps.
// Bytes never scale below 1 KB, nor times below 10 ms, so a quiet chart's
// ticks don't round to "1 B" twice.
const FLOOR: Partial<Record<Unit, number>> = {
  bytes: 1024,
  bytes_per_s: 1024,
  "bytes/s": 1024,
  ms: 10
};

export const niceMax = (raw: number, unit: Unit): number => {
  if (!Number.isFinite(raw)) return unit === "percent" ? 100 : 1;
  const peak = Math.max(raw, FLOOR[unit] ?? 0);
  if (!(peak > 0)) return unit === "percent" ? 100 : 1;
  if (unit === "percent" && peak <= 100 && peak > 50) return 100;
  const base =
    unit === "bytes" || unit === "bytes_per_s" || unit === "bytes/s"
      ? 1024 ** byteStep(peak)
      : 1;
  const v = peak / base;
  const pow = 10 ** Math.floor(Math.log10(v));
  const step = NICE.find((m) => m * pow >= v) ?? 10;
  return step * pow * base;
};

// toMs reads a time as the history endpoints may send it: Unix seconds, Unix
// milliseconds or an ISO string.
export const toMs = (t: number | string | null | undefined): number | null => {
  if (t == null) return null;
  if (typeof t === "string") {
    const parsed = Date.parse(t);
    if (!Number.isNaN(parsed)) return parsed;
    const n = Number(t);
    return Number.isFinite(n) ? toMs(n) : null;
  }
  if (!Number.isFinite(t)) return null;
  return Math.abs(t) < 1e11 ? t * 1000 : t;
};

// Times are UTC, like every time the app shows (lib/time.ts); the readout
// says so.
const long = (range: Range) => range === "7d" || range === "30d";

// xLabels are the five times under a chart, from its start to its end: a
// clock time for the short ranges (with the weekday where the day changes,
// past 6 hours), a date for the long ones, and "now" or "today" at the end
// when the chart ends now.
export const xLabels = (
  from: number,
  to: number,
  range: Range,
  now: number
): string[] => {
  const span = to - from;
  const times = [0, 0.25, 0.5, 0.75, 1].map((f) => new Date(from + f * span));
  const live = Math.abs(now - to) <= Math.max(span * 0.05, MINUTE);
  return times.map((d, i) => {
    if (i === 4 && live) return long(range) ? "today" : "now";
    if (long(range)) return shortDate(d);
    if (range !== "24h") return clock(d);
    const previous = times[i - 1];
    return i === 0 || (previous && !sameDay(previous, d))
      ? `${SHORT_WEEKDAYS[d.getUTCDay()]} ${clock(d)}`
      : clock(d);
  });
};

// readoutTime is a hovered point's time: "Tue 14:32 UTC", or "Nov 26 14:00
// UTC" on the long ranges.
export const readoutTime = (t: number, range: Range): string => {
  const d = new Date(t);
  return long(range)
    ? `${shortDate(d)} ${clockUtc(d)}`
    : `${SHORT_WEEKDAYS[d.getUTCDay()]} ${clockUtc(d)}`;
};

// Which way a change is good: up (requests), down (errors, latency) or
// neither (load).
export type Better = "up" | "down" | "none";
export type DeltaTone = "good" | "bad" | "flat";
export type Delta = { text: string; tone: DeltaTone };

// deltaOf is a figure's change against the range before, as a tile shows
// it: "+11%" as a share of the previous figure (relative), "+0.2 pt" for a
// percentage, else the difference in the figure's own unit ("−18 ms").
// "flat" when the change rounds to nothing in the text shown; undefined when
// there is nothing to compare with.
export const deltaOf = (
  value: number | null | undefined,
  previous: number | null | undefined,
  {
    unit,
    better = "none",
    relative = false
  }: { unit: Unit; better?: Better; relative?: boolean }
): Delta | undefined => {
  if (value == null || previous == null) return undefined;
  if (!Number.isFinite(value) || !Number.isFinite(previous)) return undefined;
  const diff = value - previous;
  const sign = diff < 0 ? "−" : "+";
  let size: string;
  if (relative) {
    if (previous === 0) return undefined;
    const share = Math.round((Math.abs(diff) / Math.abs(previous)) * 100);
    size = share === 0 ? "" : `${share}%`;
  } else if (unit === "percent") {
    const points = trim(Math.abs(diff).toFixed(Math.abs(diff) < 10 ? 1 : 0));
    size = Number(points) === 0 ? "" : `${points} pt`;
  } else {
    const shown = formatValue(Math.abs(diff), unit);
    size = shown === formatValue(0, unit) ? "" : shown;
  }
  if (!size) return { text: "flat", tone: "flat" };
  const tone: DeltaTone =
    better === "none"
      ? "flat"
      : diff > 0 === (better === "up")
        ? "good"
        : "bad";
  return { text: `${sign}${size}`, tone };
};
