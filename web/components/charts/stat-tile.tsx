import { Children, Fragment, isValidElement } from "react";
import { cx } from "@/lib/cx";
import type { ChartTone, Delta, DeltaTone } from "./format";
import { Sparkline, type SparkPoint } from "./sparkline";

const deltaTone: Record<DeltaTone, string> = {
  good: "text-ok",
  bad: "text-bad",
  flat: "text-ink-muted"
};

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
  delta?: Delta;
  spark?: readonly SparkPoint[];
  note?: React.ReactNode;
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

// Rows of even length: six read 3 + 3 or six across, never 5 + 1.
const statColumns: Record<number, string> = {
  1: "grid-cols-1",
  2: "grid-cols-1 @sm:grid-cols-2",
  3: "grid-cols-1 @xl:grid-cols-3",
  4: "grid-cols-1 @sm:grid-cols-2 @3xl:grid-cols-4",
  6: "grid-cols-1 @sm:grid-cols-2 @xl:grid-cols-3 @6xl:grid-cols-6"
};

// Counts into fragments: a page may pass some of its tiles in one.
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

export const StatGrid = ({
  label,
  children
}: {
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
