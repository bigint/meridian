import {
  type ChartTone,
  formatAxis,
  formatValue,
  niceMax,
  RANGE_MS,
  type Range,
  toMs,
  toneAt,
  type Unit,
  xLabels
} from "./format";
import { percent } from "./vars";

export type ChartSeries = {
  key: string;
  label: string;
  unit?: string;
  points: readonly (readonly (number | string | null)[])[];
  tone?: ChartTone;
  dash?: boolean;
};

export type ChartDeploy = {
  at: number | string;
  label: string;
  deployment_id?: string;
};

export type ChartKind = "area" | "line" | "bars";

export const W = 600; // viewBox width
const UNITS: Unit[] = [
  "cores",
  "percent",
  "bytes",
  "bytes/s",
  "req/min",
  "load",
  "ms",
  "count"
];
export const isUnit = (u: unknown): u is Unit =>
  typeof u === "string" && (UNITS as string[]).includes(u);
export const NO_DEPLOYS: readonly ChartDeploy[] = [];
const MAX_SLOTS = 400;

type Drawn = {
  key: string;
  label: string;
  tone: ChartTone;
  dash: boolean;
  values: Map<number, number | null>; // keyed by time, ms
  line: string;
  area: string;
  bars: string;
};

export type Mark = { key: string; label: string; href?: string; at: number };

export type Tag = {
  key: string;
  marks: Mark[];
  at: number; // 0–1 across the plot
  lifted: boolean;
  align: "start" | "middle" | "end";
};

export const tagText = (marks: Mark[]) =>
  marks.length === 1 ? (marks[0]?.label ?? "") : `${marks.length} deploys`;
// text-2xs is about 6.5 px a character, plus padding.
const tagWidth = (text: string) => text.length * 6.5 + 12;
const TAG_GAP = 6;
const TAG_INSET = 6; // px a start or end tag reaches past its line

// Tags that would touch drop a row; with no room in either row they merge ("2 deploys").
export const layTags = (marks: readonly Mark[], px: number): Tag[] => {
  const groups = marks.map((m) => [m]);
  for (;;) {
    const tags: Tag[] = [];
    const right = [Number.NEGATIVE_INFINITY, Number.NEGATIVE_INFINITY];
    let clash = -1;
    for (const [i, group] of groups.entries()) {
      const first = group[0];
      const lastMark = group[group.length - 1];
      if (!first || !lastMark) continue;
      const at = (first.at + lastMark.at) / 2;
      const align = at > 0.9 ? "end" : at < 0.1 ? "start" : "middle";
      const w = tagWidth(tagText(group));
      const x = at * px;
      const left =
        align === "start"
          ? x - TAG_INSET
          : align === "end"
            ? x + TAG_INSET - w
            : x - w / 2;
      const row = right.findIndex((r) => left >= r + TAG_GAP);
      if (row < 0) {
        clash = i;
        break;
      }
      right[row] = left + w;
      tags.push({
        key: group.map((m) => m.key).join(","),
        marks: group,
        at,
        lifted: row === 1,
        align
      });
    }
    if (clash <= 0) return tags;
    const [moved] = groups.splice(clash, 1);
    groups[clash - 1]?.push(...(moved ?? []));
  }
};

export const f1 = (n: number) => n.toFixed(1);

const readSeries = (shown: readonly ChartSeries[]) => {
  const read = shown.map((s) => {
    const values = new Map<number, number | null>();
    for (const point of s.points) {
      const t = toMs(point[0]);
      const v = point[1];
      if (t == null) continue;
      values.set(t, typeof v === "number" && Number.isFinite(v) ? v : null);
    }
    return values;
  });
  const times = [...new Set(read.flatMap((m) => [...m.keys()]))].sort(
    (a, b) => a - b
  );
  return { read, times };
};

const slotCount = (kind: ChartKind, times: number[], span: number) => {
  let step = Number.POSITIVE_INFINITY;
  for (let i = 1; i < times.length; i++) {
    const a = times[i - 1];
    const b = times[i];
    if (a !== undefined && b !== undefined && b > a) {
      step = Math.min(step, b - a);
    }
  }
  return kind === "bars"
    ? Number.isFinite(step)
      ? Math.min(Math.round(span / step) + 1, MAX_SLOTS)
      : Math.max(times.length, 1)
    : 0;
};

const peakOf = (kind: ChartKind, read: Map<number, number | null>[]) => {
  const stacks = new Map<number, number>();
  let peak = 0;
  read.forEach((values) => {
    for (const [t, v] of values) {
      if (v == null) continue;
      if (kind === "bars") {
        const total = (stacks.get(t) ?? 0) + Math.max(v, 0);
        stacks.set(t, total);
        peak = Math.max(peak, total);
      } else {
        peak = Math.max(peak, v);
      }
    }
  });
  return peak;
};

type Scale = {
  kind: ChartKind;
  H: number;
  slot: number;
  times: number[];
  below: Map<number, number>;
  x: (t: number) => number;
  y: (v: number) => number;
};

const barsPath = (values: Map<number, number | null>, sc: Scale) => {
  const { slot, below, x, y } = sc;
  let bars = "";
  const width = slot * 0.68;
  for (const [t, v] of values) {
    if (v == null || v <= 0) continue;
    const base = below.get(t) ?? 0;
    below.set(t, base + v);
    const h = y(base) - y(base + v);
    if (h > 0.2) {
      bars += `M${f1(x(t) - width / 2)} ${f1(y(base + v))}h${f1(width)}v${f1(h)}h-${f1(width)}Z`;
    }
  }
  return bars;
};

const linePaths = (values: Map<number, number | null>, sc: Scale) => {
  const { H, times, x, y } = sc;
  let line = "";
  let area = "";
  let first: number | null = null;
  let last: number | null = null;
  let segment = "";
  const close = () => {
    if (first != null && last != null && last > first) {
      area += `${segment}L${f1(x(last))} ${H}L${f1(x(first))} ${H}Z`;
    }
    // A lone point: a dot (the line's round cap).
    if (first != null && first === last) line += "h0.01";
    first = null;
    last = null;
    segment = "";
  };
  for (const t of times) {
    if (!values.has(t)) continue;
    const v = values.get(t);
    if (v == null) {
      close();
      continue;
    }
    const move = `${segment ? "L" : "M"}${f1(x(t))} ${f1(y(v))}`;
    segment += move;
    line += move;
    first ??= t;
    last = t;
  }
  close();
  return { line, area };
};

const drawSeries = (
  s: ChartSeries,
  si: number,
  read: Map<number, number | null>[],
  sc: Scale
): Drawn => {
  const values = read[si] ?? new Map<number, number | null>();
  const tone = s.tone ?? toneAt(si);
  const dash = s.dash ?? false;
  let line = "";
  let area = "";
  let bars = "";
  if (sc.kind === "bars") {
    bars = barsPath(values, sc);
  } else {
    ({ line, area } = linePaths(values, sc));
    const shaded = sc.kind === "area" && !dash && /^[1-4]$/.test(tone);
    if (!shaded) area = "";
  }
  return { key: s.key, label: s.label, tone, dash, values, line, area, bars };
};

const deployMarks = (
  deploys: readonly ChartDeploy[],
  start: number,
  end: number,
  x: (t: number) => number
): Mark[] =>
  deploys
    .map((d, i) => ({ d, i, t: toMs(d.at) }))
    .filter(
      (m): m is { d: ChartDeploy; i: number; t: number } =>
        m.t != null && m.t >= start && m.t <= end
    )
    .sort((a, b) => a.t - b.t)
    .map(({ d, i, t }) => ({
      key: `${d.deployment_id ?? d.label}-${i}`,
      label: d.label,
      href: d.deployment_id ? `/deployments/${d.deployment_id}` : undefined,
      at: x(t) / W
    }));

const latestOf = (drawn: Drawn[], times: number[], unit: Unit) =>
  drawn
    .map((s) => {
      const t = [...times].reverse().find((t) => s.values.get(t) != null);
      return t == null
        ? null
        : `${s.label} ${formatValue(s.values.get(t), unit)}`;
    })
    .filter(Boolean);

export const draw = ({
  kind,
  series,
  deploys,
  unit,
  max,
  limit,
  height: H,
  range,
  from,
  to,
  now
}: {
  kind: ChartKind;
  series: readonly ChartSeries[];
  deploys: readonly ChartDeploy[];
  unit: Unit;
  max?: number;
  limit?: { value: number; label: string };
  height: number;
  range: Range;
  from?: number | string;
  to?: number | string;
  now: number;
}) => {
  const shown = series.slice(0, 4);
  const { read, times } = readSeries(shown);

  const end = times[times.length - 1] ?? toMs(to) ?? now;
  const start = toMs(from) ?? times[0] ?? end - RANGE_MS[range];
  const span = end > start ? end - start : RANGE_MS[range];

  const slots = slotCount(kind, times, span);
  const slot = slots ? W / slots : 0;
  const x = (t: number) => slot / 2 + ((t - start) / span) * (W - slot);

  let peak = peakOf(kind, read);
  if (limit) peak = Math.max(peak, limit.value);
  const top = max != null && max > 0 ? max : niceMax(peak, unit);
  const y = (v: number) => H - Math.min(Math.max(v / top, 0), 1) * H;

  const below = new Map<number, number>();
  const sc: Scale = { kind, H, slot, times, below, x, y };
  const drawn: Drawn[] = shown.map((s, si) => drawSeries(s, si, read, sc));

  const marks = deployMarks(deploys, start, end, x);

  const limitAt = limit ? Math.min(Math.max(limit.value / top, 0), 1) : null;
  const latest = latestOf(drawn, times, unit);
  return {
    x,
    times,
    drawn,
    marks,
    empty: drawn.every((s) => [...s.values.values()].every((v) => v == null)),
    grid: `M0 0H${W}M0 ${f1(H / 2)}H${W}`,
    base: `M0 ${H}H${W}`,
    deployD: marks.map((m) => `M${f1(m.at * W)} 0V${H}`).join(""),
    limitD: limitAt == null ? "" : `M0 ${f1(H - limitAt * H)}H${W}`,
    limitTop: limitAt == null ? "0%" : percent(1 - limitAt),
    ticks: [formatAxis(top, unit), formatAxis(top / 2, unit), "0"],
    xs: xLabels(start, end, range, now),
    latest: latest.length ? `Latest: ${latest.join(", ")}.` : "No data."
  };
};

export type Plot = ReturnType<typeof draw>;
