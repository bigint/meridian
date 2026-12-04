"use client";

import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { cx } from "@/lib/cx";
import { f1, type Plot, W } from "./draw";
import {
  type ChartTone,
  formatValue,
  type Range,
  readoutTime,
  type Unit
} from "./format";
import { Key } from "./stack-bar";
import { percent, useVars } from "./vars";

const KEYS = ["ArrowLeft", "ArrowRight", "Home", "End", "Escape"];

type Hover = { t: number; keys: boolean } | null;

// The hovered time over the plot, with its cursor and readout: from the
// pointer, or from the arrow keys once the plot has focus (Home and End jump
// to the ends, Escape lets go), read out to screen readers too. Its own
// component, so moving the pointer redraws only the cursor, and only when
// the pointer reaches another time.
export const HoverLayer = ({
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
  const [hover, setHover] = useState<Hover>(null);
  const layer = useRef<HTMLDivElement>(null);
  const { x, times } = plot;
  // The listeners read the plot drawn last, so they are added once rather
  // than again with every new answer.
  const latest = useRef({ x, times });
  useLayoutEffect(() => {
    latest.current = { x, times };
  }, [x, times]);

  useEffect(() => {
    const el = layer.current;
    if (!el) return;
    const move = (event: PointerEvent) => {
      const { x, times } = latest.current;
      const box = el.getBoundingClientRect();
      if (box.width === 0 || times.length === 0) return;
      const at = ((event.clientX - box.left) / box.width) * W;
      let best: number | null = null;
      for (const t of times) {
        if (best == null || Math.abs(x(t) - at) < Math.abs(x(best) - at)) {
          best = t;
        }
      }
      if (best == null) return;
      const t = best;
      // The same time as now: no new state, so nothing redraws.
      setHover((h) => (h && !h.keys && h.t === t ? h : { t, keys: false }));
    };
    const leave = () => setHover((h) => (h?.keys ? h : null));
    const key = (event: KeyboardEvent) => {
      const { times } = latest.current;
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
        if (t == null) return null;
        return h?.keys && h.t === t ? h : { t, keys: true };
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
  }, []);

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
