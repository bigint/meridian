import { Children, Fragment, isValidElement } from "react";
import { cx } from "@/lib/cx";
import type { ChartTone, Delta, DeltaTone } from "./format";
import { Sparkline, type SparkPoint } from "./sparkline";

const deltaTone: Record<DeltaTone, string> = {
  good: "text-ok",
  bad: "text-bad",
  flat: "text-ink-muted"
};

// A key figure: its label and change on top, the number, a sparkline and a
// note. children take the sparkline's place (a StackBar, say).
export const StatTile = ({
  label,
  value,
  delta,
  spark,
  note,
  tone = "1",
  children
}: {
  label: string;
  value: React.ReactNode;
  // The change against the previous range; good is green whichever way it
  // went, so a falling error rate is good.
  delta?: Delta;
  spark?: readonly SparkPoint[];
  note?: React.ReactNode;
  // The sparkline's colour.
  tone?: ChartTone;
  children?: React.ReactNode;
}) => {
  return (
    // biome-ignore lint/a11y/useSemanticElements: a tile of figures, not form controls, so not a fieldset
    <div
      className="flex min-w-0 flex-col gap-1.5 rounded-card border border-line bg-canvas px-4 pt-3.5 pb-3"
      role="group"
      aria-label={label}
    >
      <div className="flex items-center justify-between gap-2">
        <span className="min-w-0 truncate text-xs font-medium text-ink-muted">
          {label}
        </span>
        {delta && (
          <span
            className={cx(
              "shrink-0 text-xs font-medium whitespace-nowrap",
              deltaTone[delta.tone]
            )}
          >
            {delta.text}
          </span>
        )}
      </div>
      <div className="text-2xl/8 font-semibold tracking-tight">{value}</div>
      {children ?? (spark && <Sparkline points={spark} tone={tone} />)}
      {note && <span className="text-xs text-ink-muted">{note}</span>}
    </div>
  );
};

// The columns for a count of tiles, by the width the grid has (each tile
// 180px or more): rows of even length, so six read 3 + 3 or six across,
// never 5 + 1. Other counts take as many across as fit.
const statColumns: Record<number, string> = {
  1: "grid-cols-1",
  2: "grid-cols-1 @sm:grid-cols-2",
  3: "grid-cols-1 @xl:grid-cols-3",
  4: "grid-cols-1 @sm:grid-cols-2 @3xl:grid-cols-4",
  6: "grid-cols-1 @sm:grid-cols-2 @xl:grid-cols-3 @6xl:grid-cols-6"
};

// How many tiles there are, counting into fragments: a page may pass some
// of its tiles in one.
const countTiles = (children: React.ReactNode): number => {
  return Children.toArray(children).reduce<number>(
    (n, child) =>
      n +
      (isValidElement<{ children?: React.ReactNode }>(child) &&
      child.type === Fragment
        ? countTiles(child.props.children)
        : 1),
    0
  );
};

// Stat tiles side by side.
export const StatGrid = ({
  label,
  children
}: {
  // What the tiles sum up, for screen readers.
  label: string;
  children: React.ReactNode;
}) => {
  const count = countTiles(children);
  return (
    <section className="@container" aria-label={label}>
      <div
        className={cx("grid gap-3", statColumns[count] ?? "grid-cols-stats")}
      >
        {children}
      </div>
    </section>
  );
};

// Charts side by side, as many across as fit at 420px or more.
// pairs lays the charts two across (one on narrow screens), for a grid of
// four that would leave one alone at three across.
export const ChartGrid = ({
  label,
  pairs,
  children
}: {
  label: string;
  pairs?: boolean;
  children: React.ReactNode;
}) => {
  return (
    <section
      className={`grid gap-4 ${pairs ? "lg:grid-cols-2" : "grid-cols-charts"}`}
      aria-label={label}
    >
      {children}
    </section>
  );
};
