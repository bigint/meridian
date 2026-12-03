"use client";

import { cx } from "@/lib/cx";
import { type ChartTone, toneBg, toneText } from "./format";
import { percent, useVars } from "./vars";

type StackPart = { label: string; value: number; tone: ChartTone };

const share = (part: number, total: number) => (total > 0 ? part / total : 0);

// A bar split into parts by value: status codes, kinds, where containers
// run. Pair it with a Legend or a facts list keyed with Key.
export const StackBar = ({
  parts,
  label,
  className
}: {
  parts: readonly StackPart[];
  // What it shows, for screen readers; "2xx 96.1%, 3xx 2.6%" when not given.
  label?: string;
  // Layout only: margin.
  className?: string;
}) => {
  const total = parts.reduce((sum, p) => sum + Math.max(p.value, 0), 0);
  const said =
    label ??
    parts
      .map(
        (p) =>
          `${p.label} ${(share(Math.max(p.value, 0), total) * 100).toFixed(1)}%`
      )
      .join(", ");
  return (
    <div
      className={cx(
        "flex h-2 gap-0.5 overflow-hidden rounded-full bg-raised",
        className
      )}
      role="img"
      aria-label={said}
    >
      {parts.map((p) =>
        p.value > 0 ? (
          <Part key={p.label} share={share(p.value, total)} tone={p.tone} />
        ) : null
      )}
    </div>
  );
};

const Part = ({ share, tone }: { share: number; tone: ChartTone }) => {
  const ref = useVars<HTMLElement>({ "--share": percent(share) });
  return (
    <i ref={ref} className={cx("block h-full w-(--share,0%)", toneBg[tone])} />
  );
};

// A series' colour key: a short rounded bar, for legends and facts lists,
// or a dashed one for a dashed line (p99).
export const Key = ({
  tone,
  dash = false
}: {
  tone: ChartTone;
  dash?: boolean;
}) => {
  return (
    <span
      className={cx(
        "inline-block w-2.5",
        dash
          ? cx("border-t-3 border-dashed border-current", toneText[tone])
          : cx("h-0.75 rounded-xs", toneBg[tone])
      )}
      aria-hidden="true"
    />
  );
};

// Keys and their labels in a row, as under a stacked bar or by a chart's
// title.
export const Legend = ({
  items
}: {
  items: readonly { label: React.ReactNode; tone: ChartTone; dash?: boolean }[];
}) => {
  return (
    <div className="flex flex-wrap gap-3.5 text-xs text-ink-muted">
      {items.map((item, i) => (
        <span
          // biome-ignore lint/suspicious/noArrayIndexKey: a legend's order is its identity
          key={i}
          className="inline-flex items-center gap-1.5"
        >
          <Key tone={item.tone} dash={item.dash} />
          {item.label}
        </span>
      ))}
    </div>
  );
};
