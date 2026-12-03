"use client";

import Link from "next/link";
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { cx } from "@/lib/cx";
import {
  type ChartTone,
  formatAxis,
  formatValue,
  niceMax,
  RANGE_MS,
  RANGE_WORDS,
  type Range,
  readoutTime,
  toMs,
  toneAt,
  toneText,
  type Unit,
  xLabels
} from "./format";
import { Key, Legend } from "./stack-bar";
import { percent, useVars } from "./vars";

// One line, area or stack of bars: a history series ({key, label, unit,
// points: [[t, v]]}) as the history endpoints send it, with an optional tone
// (1 to 4 by position when not given) and a dashed line (p99, say).
export type ChartSeries = {
  key: string;
  label: string;
  unit?: string;
  points: readonly (readonly (number | string | null)[])[];
  tone?: ChartTone;
  dash?: boolean;
};

// A deploy marker: when it went live and its tag ("api #42"). With a
// deployment_id, the tag links to the deployment.
export type ChartDeploy = {
  at: number | string;
  label: string;
  deployment_id?: number;
};

type ChartKind = "area" | "line" | "bars";

const W = 600; // the viewBox's width; the height is the chart's, in px
const UNITS: Unit[] = [
  "cores",
  "percent",
  "bytes",
  "bytes/s",
  "bytes_per_s",
  "req/min",
  "per_min",
  "load",
  "ms",
  "count"
];
const isUnit = (u: unknown): u is Unit =>
  typeof u === "string" && (UNITS as string[]).includes(u);
const NO_DEPLOYS: readonly ChartDeploy[] = [];
const MAX_SLOTS = 400; // bars never thinner than a 400th of the plot

type Drawn = {
  key: string;
  label: string;
  tone: ChartTone;
  dash: boolean;
  values: Map<number, number | null>; // by time, ms
  line: string;
  area: string;
  bars: string;
};

// A deploy marker's line, 0–1 across the plot.
type Mark = { key: string; label: string; href?: string; at: number };

// A tag over the deploy lines: one deploy's, or "3 deploys" for several
// too close to label apart, with each one's tag on hover. lifted drops it a
// row, inside the plot.
type Tag = {
  key: string;
  marks: Mark[];
  at: number; // 0–1 across the plot
  lifted: boolean;
  align: "start" | "middle" | "end";
};

// A tag's text, and roughly how wide it is in px: text-2xs (11 px) at about
// 6.5 px a character, and its padding.
const tagText = (marks: Mark[]) =>
  marks.length === 1 ? (marks[0]?.label ?? "") : `${marks.length} deploys`;
const tagWidth = (text: string) => text.length * 6.5 + 12;
const TAG_GAP = 6; // px between two tags in a row
const TAG_INSET = 6; // px a start or end tag reaches past its line

// The tags for the deploy lines on a plot px wide: each in the top row, or
// a row lower when it would touch the one before it there; a deploy with no
// room in either row joins the tag before it, which then reads "2 deploys"
// (and joins the one before it in turn if it has grown into it). No two tags
// overlap.
const layTags = (marks: readonly Mark[], px: number): Tag[] => {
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

const f1 = (n: number) => n.toFixed(1);

// The x of each time, the y of each value, and every path, worked out once
// per answer.
const draw = ({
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

  // The plot runs from the range's start to the newest point: the series'
  // own times when there are no from and to.
  const end = times[times.length - 1] ?? toMs(to) ?? now;
  const start = toMs(from) ?? times[0] ?? end - RANGE_MS[range];
  const span = end > start ? end - start : RANGE_MS[range];

  // Bars stand in slots one step wide, the first and last whole.
  let step = Number.POSITIVE_INFINITY;
  for (let i = 1; i < times.length; i++) {
    const a = times[i - 1];
    const b = times[i];
    if (a !== undefined && b !== undefined && b > a) {
      step = Math.min(step, b - a);
    }
  }
  const slots =
    kind === "bars"
      ? Number.isFinite(step)
        ? Math.min(Math.round(span / step) + 1, MAX_SLOTS)
        : Math.max(times.length, 1)
      : 0;
  const slot = slots ? W / slots : 0;
  const x = (t: number) => slot / 2 + ((t - start) / span) * (W - slot);

  // The scale: max, or a round number above the highest point (the
  // highest stack, for bars) and the limit.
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
  if (limit) peak = Math.max(peak, limit.value);
  const top = max != null && max > 0 ? max : niceMax(peak, unit);
  const y = (v: number) => H - Math.min(Math.max(v / top, 0), 1) * H;

  const below = new Map<number, number>();
  const drawn: Drawn[] = shown.map((s, si) => {
    const values = read[si] ?? new Map<number, number | null>();
    const tone = s.tone ?? toneAt(si);
    const dash = s.dash ?? false;
    let line = "";
    let area = "";
    let bars = "";
    if (kind === "bars") {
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
    } else {
      let first: number | null = null;
      let last: number | null = null;
      let segment = "";
      const close = () => {
        if (first != null && last != null && last > first) {
          area += `${segment}L${f1(x(last))} ${H}L${f1(x(first))} ${H}Z`;
        }
        // A lone point between gaps: a dot (the line's round cap).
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
      const shaded = kind === "area" && !dash && /^[1-4]$/.test(tone);
      if (!shaded) area = "";
    }
    return { key: s.key, label: s.label, tone, dash, values, line, area, bars };
  });

  // The deploys in the plot, oldest first; their tags are laid out once the
  // plot's width is known (layTags).
  const marks: Mark[] = deploys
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

  const limitAt = limit ? Math.min(Math.max(limit.value / top, 0), 1) : null;
  // What the plot says to a screen reader: each series' latest value.
  const latest = drawn
    .map((s) => {
      const t = [...times].reverse().find((t) => s.values.get(t) != null);
      return t == null
        ? null
        : `${s.label} ${formatValue(s.values.get(t), unit)}`;
    })
    .filter(Boolean);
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

// A history chart: a title, its figure and a line under it, a legend when
// there's more than one series, then the plot with its y ticks (max, half,
// 0), times along the bottom and deploys marked. Hovering reads out every
// series at that time. bare drops the card around it.
export const Chart = ({
  title,
  value,
  sub,
  kind,
  series,
  deploys = NO_DEPLOYS,
  unit,
  max,
  limit,
  height = 140,
  bare = false,
  range,
  from,
  to
}: {
  title: string;
  value?: React.ReactNode;
  sub?: React.ReactNode;
  kind: ChartKind;
  // Up to 4; any past that are left out.
  series: readonly ChartSeries[];
  deploys?: readonly ChartDeploy[];
  // The first series' unit when not given.
  unit?: Unit;
  // The top of the scale, in the series' unit; a round number above the
  // highest point when not given.
  max?: number;
  // A dotted line at value, labelled ("1 GB limit").
  limit?: { value: number; label: string };
  // The plot's height in px.
  height?: number;
  bare?: boolean;
  range: Range;
  // The range the answer covers ({from, to} of a history answer).
  from?: number | string;
  to?: number | string;
}) => {
  const shownUnit: Unit =
    unit ?? (isUnit(series[0]?.unit) ? series[0].unit : "count");
  const H = height;
  const plot = useMemo(
    () =>
      draw({
        kind,
        series,
        deploys,
        unit: shownUnit,
        max,
        limit,
        height: H,
        range,
        from,
        to,
        now: Date.now()
      }),
    [kind, series, deploys, shownUnit, max, limit, H, range, from, to]
  );

  const frame = useVars<HTMLDivElement>({
    "--chart-h": `${H}px`,
    "--limit": plot.limitTop
  });
  const [area, px] = useWidth<HTMLDivElement>();
  const tags = useMemo(() => layTags(plot.marks, px), [plot.marks, px]);

  return (
    <div
      className={cx(
        "flex min-w-0 flex-col",
        !bare && "rounded-tile border border-line bg-canvas"
      )}
    >
      <div
        className={cx(
          "flex flex-wrap items-start justify-between gap-3",
          !bare && "px-4 pt-3.5"
        )}
      >
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-xs font-medium text-ink-muted">{title}</span>
          {value != null && (
            <span className="text-lg/6 font-semibold">{value}</span>
          )}
          {sub != null && <span className="text-xs text-ink-muted">{sub}</span>}
        </div>
        {plot.drawn.length > 1 && (
          <Legend
            items={plot.drawn.map((s) => ({
              label: s.label,
              tone: s.tone,
              dash: s.dash
            }))}
          />
        )}
      </div>
      <div className={bare ? "pt-3" : "px-4 pt-4 pb-3.5"}>
        <div ref={frame} className="relative pr-14.5">
          <div ref={area} className="relative">
            <svg
              className="block w-full overflow-visible"
              viewBox={`0 0 ${W} ${H}`}
              height={H}
              preserveAspectRatio="none"
              role="img"
              aria-label={`${title}, ${RANGE_WORDS[range]}. ${plot.latest}`}
            >
              <path data-chart="grid" d={plot.grid} />
              {plot.drawn.map(
                (s) =>
                  s.area && (
                    <path
                      key={`area-${s.key}`}
                      data-chart="area"
                      data-tone={s.tone}
                      className={toneText[s.tone]}
                      d={s.area}
                    />
                  )
              )}
              {plot.drawn.map(
                (s) =>
                  s.bars && (
                    <path
                      key={`bars-${s.key}`}
                      data-chart="bars"
                      className={toneText[s.tone]}
                      d={s.bars}
                    />
                  )
              )}
              {plot.drawn.map(
                (s) =>
                  s.line && (
                    <path
                      key={`line-${s.key}`}
                      data-chart="line"
                      data-dash={s.dash ? "" : undefined}
                      className={toneText[s.tone]}
                      d={s.line}
                    />
                  )
              )}
              {plot.limitD && <path data-chart="limit" d={plot.limitD} />}
              {plot.deployD && <path data-chart="deploy" d={plot.deployD} />}
              <path data-chart="base" d={plot.base} />
            </svg>
            <HoverLayer
              plot={plot}
              height={H}
              range={range}
              unit={shownUnit}
              title={title}
            />
            {tags.map((tag) => (
              <DeployTag key={tag.key} tag={tag} />
            ))}
            {limit && (
              <span className="absolute top-(--limit) left-1 -translate-y-full text-2xs text-ink-muted">
                {limit.label}
              </span>
            )}
            {plot.empty && (
              <p className="absolute inset-0 flex items-center justify-center text-xs text-ink-muted">
                No data in this range.
              </p>
            )}
          </div>
          <div className="pointer-events-none absolute top-0 right-0 flex h-(--chart-h) w-13 flex-col justify-between text-end text-2xs text-ink-muted">
            {plot.ticks.map((tick, i) => (
              <span
                // biome-ignore lint/suspicious/noArrayIndexKey: the ticks are top, half and zero
                key={i}
                className="leading-none whitespace-nowrap"
              >
                {tick}
              </span>
            ))}
          </div>
          <div className="flex justify-between pt-1.5 text-2xs/5 text-ink-muted">
            {plot.xs.map((label, i) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: five evenly spaced times
              <span key={i}>{label}</span>
            ))}
          </div>
        </div>
      </div>
    </div>
  );
};

type Plot = ReturnType<typeof draw>;
const KEYS = ["ArrowLeft", "ArrowRight", "Home", "End", "Escape"];

// The hovered time over the plot, with its cursor and readout: from the
// pointer, or from the arrow keys once the plot has focus (Home and End jump
// to the ends, Escape lets go), read out to screen readers too. Its own
// component, so moving the pointer redraws only the cursor.
const HoverLayer = ({
  plot,
  height: H,
  range,
  unit,
  title
}: {
  plot: Plot;
  height: number;
  range: Range;
  unit: Unit;
  title: string;
}) => {
  const [hover, setHover] = useState<{ t: number; keys: boolean } | null>(null);
  const layer = useRef<HTMLDivElement>(null);
  const { x, times } = plot;
  useEffect(() => {
    const el = layer.current;
    if (!el) return;
    const move = (event: PointerEvent) => {
      const box = el.getBoundingClientRect();
      if (box.width === 0 || times.length === 0) return;
      const at = ((event.clientX - box.left) / box.width) * W;
      let best: number | null = null;
      for (const t of times) {
        if (best == null || Math.abs(x(t) - at) < Math.abs(x(best) - at)) {
          best = t;
        }
      }
      if (best != null) setHover({ t: best, keys: false });
    };
    const leave = () => setHover((h) => (h?.keys ? h : null));
    const key = (event: KeyboardEvent) => {
      const name = event.key;
      if (!KEYS.includes(name) || times.length === 0) return;
      event.preventDefault();
      setHover((h) => {
        if (name === "Escape") return null;
        const last = times.length - 1;
        const i = h == null ? -1 : times.indexOf(h.t);
        const next =
          name === "Home"
            ? 0
            : name === "End" || i < 0
              ? last
              : name === "ArrowLeft"
                ? Math.max(i - 1, 0)
                : Math.min(i + 1, last);
        const t = times[next];
        return t == null ? null : { t, keys: true };
      });
    };
    const blur = () => setHover(null);
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerleave", leave);
    el.addEventListener("keydown", key);
    el.addEventListener("blur", blur);
    return () => {
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerleave", leave);
      el.removeEventListener("keydown", key);
      el.removeEventListener("blur", blur);
    };
  }, [x, times]);

  const t = hover?.t;
  const time = t == null ? "" : readoutTime(t, range);
  const rows =
    t == null
      ? []
      : plot.drawn.map((s) => ({
          key: s.key,
          label: s.label,
          tone: s.tone,
          dash: s.dash,
          value: formatValue(s.values.get(t), unit)
        }));
  const said = hover?.keys
    ? `${time}: ${rows.map((r) => `${r.label} ${r.value}`).join(", ")}`
    : "";

  return (
    <>
      <div
        ref={layer}
        // biome-ignore lint/a11y/noNoninteractiveTabindex: the arrow keys step through the plot's times
        tabIndex={0}
        role="application"
        aria-label={`${title}: use the arrow keys to read values`}
        className="absolute inset-0 touch-pan-y"
      >
        {t != null && (
          <svg
            className="pointer-events-none absolute inset-0 h-full w-full overflow-visible"
            viewBox={`0 0 ${W} ${H}`}
            preserveAspectRatio="none"
            aria-hidden="true"
          >
            <path data-chart="cursor" d={`M${f1(x(t))} 0V${H}`} />
          </svg>
        )}
        {t != null && <Readout at={x(t) / W} time={time} rows={rows} />}
      </div>
      <p className="sr-only" aria-live="polite">
        {said}
      </p>
    </>
  );
};

// useWidth is an element's width in px, kept up to date as it resizes: 600
// (the viewBox's) until it has been measured.
const useWidth = <T extends HTMLElement>() => {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(W);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const read = () => {
      if (el.clientWidth > 0) setWidth(el.clientWidth);
    };
    read();
    const observer = new ResizeObserver(read);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return [ref, width] as const;
};

const tagAlign = {
  start: "-translate-x-1.5",
  middle: "-translate-x-1/2",
  end: "ms-1.5 -translate-x-full"
};
const listAlign = {
  start: "left-0",
  middle: "left-1/2 -translate-x-1/2",
  end: "right-0"
};

const tagClass =
  "inline-flex items-center rounded-sm bg-accent-soft px-1.25 text-2xs font-medium whitespace-nowrap text-accent-strong";

// One deploy's tag: a link to the deployment when there is one.
const TagLabel = ({ mark, className }: { mark: Mark; className?: string }) => {
  return mark.href ? (
    <Link href={mark.href} className={cx(tagClass, className)}>
      {mark.label}
    </Link>
  ) : (
    <span className={cx(tagClass, className)}>{mark.label}</span>
  );
};

// A deploy's tag above the plot (or a row lower, inside it, when it would
// crowd the one before), centred on its line, or kept inside the plot's
// edges. Deploys too close to tag apart share one, "2 deploys", that lists
// each on hover or focus.
const DeployTag = ({ tag }: { tag: Tag }) => {
  const ref = useVars<HTMLDivElement>({ "--at": percent(tag.at) });
  const [one] = tag.marks;
  const names = tag.marks.map((m) => m.label).join(", ");
  return (
    <div
      ref={ref}
      className={cx(
        "group absolute left-(--at) z-20 flex",
        tag.lifted ? "top-2.5" : "-top-2.5",
        tagAlign[tag.align]
      )}
    >
      {tag.marks.length === 1 && one ? (
        <TagLabel mark={one} />
      ) : (
        <>
          <button
            type="button"
            className={cx(tagClass, "cursor-default border-0")}
            aria-label={`${tag.marks.length} deploys: ${names}`}
          >
            {tagText(tag.marks)}
          </button>
          <div
            className={cx(
              "absolute top-full hidden pt-1 group-focus-within:flex group-hover:flex",
              listAlign[tag.align]
            )}
          >
            <div className="flex flex-col gap-1 rounded-md border border-line bg-canvas p-1.5 shadow-md">
              {tag.marks.map((m) => (
                <TagLabel key={m.key} mark={m} />
              ))}
            </div>
          </div>
        </>
      )}
    </div>
  );
};

// The hovered time's values, beside the cursor: to its right on the left
// half of the plot, to its left on the right half.
const Readout = ({
  at,
  time,
  rows
}: {
  at: number;
  time: string;
  rows: {
    key: string;
    label: string;
    tone: ChartTone;
    dash: boolean;
    value: string;
  }[];
}) => {
  const ref = useVars<HTMLDivElement>({ "--at": percent(at) });
  return (
    <div
      ref={ref}
      className={cx(
        "pointer-events-none absolute top-1 left-(--at) z-10 flex min-w-32 flex-col gap-0.5 rounded-md border border-line bg-canvas px-2.5 py-1.5 text-xs shadow-md",
        at > 0.5 ? "-ms-2 -translate-x-full" : "ms-2"
      )}
      aria-hidden="true"
    >
      <span className="text-ink-muted">{time}</span>
      {rows.map((row) => (
        <span key={row.key} className="flex items-center gap-1.5">
          <Key tone={row.tone} dash={row.dash} />
          <span className="text-ink-muted">{row.label}</span>
          <span className="ms-auto ps-3 font-medium whitespace-nowrap">
            {row.value}
          </span>
        </span>
      ))}
    </div>
  );
};
