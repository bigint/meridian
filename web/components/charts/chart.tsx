import { useMemo } from "react";
import { cx } from "@/lib/cx";
import { ChartLegend, Ticks, XLabels } from "./chart-parts";
import {
  type ChartDeploy,
  type ChartKind,
  type ChartSeries,
  draw,
  isUnit,
  NO_DEPLOYS,
  type Plot
} from "./draw";
import { type Range, readoutTime, type Unit } from "./format";
import { nearest, useHoverSync } from "./hover-sync";
import { MetricPlot } from "./metric-plot";
import { readouts } from "./metric-values";

export type { ChartDeploy, ChartSeries } from "./draw";

// The hovered time, and the deploy that lands on it.
const when = (plot: Plot, t: number, range: Range) => {
  const gap = (plot.times[1] ?? 0) - (plot.times[0] ?? 0);
  const deploy = plot.marks.find((m) => Math.abs(m.t - t) <= gap / 2);
  return `${readoutTime(t, range)}${deploy ? ` · ${deploy.label}` : ""}`;
};

export const Chart = ({
  title,
  value,
  legend: idleLegend,
  kind,
  series,
  deploys = NO_DEPLOYS,
  unit,
  max,
  limit,
  height = 150,
  bare = false,
  range,
  from,
  to,
  head,
  suffix = "",
  peers = false,
  focus
}: {
  title: string;
  // Off the hover: the title's value and legend values, in place of the newest.
  value?: string;
  legend?: Record<string, string>;
  kind: ChartKind;
  // Up to 4, or every one with focus; any past that are left out.
  series: readonly ChartSeries[];
  deploys?: readonly ChartDeploy[];
  unit?: Unit;
  max?: number;
  limit?: { value: number; label: string };
  height?: number;
  bare?: boolean;
  range: Range;
  from?: number | string;
  to?: number | string;
  // The series the title's value reads; the first if not given.
  head?: string;
  suffix?: string;
  // Series are servers or services: the title keeps value on the hover.
  peers?: boolean;
  // Series are replicas: the one picked, or null for none.
  focus?: string | null;
}) => {
  const shownUnit: Unit =
    unit ?? (isUnit(series[0]?.unit) ? series[0].unit : "count");
  const many = focus !== undefined;
  const plot = useMemo(
    () =>
      draw({
        kind,
        series,
        deploys,
        unit: shownUnit,
        max,
        limit,
        height,
        range,
        from,
        to,
        now: Date.now(),
        cap: many ? series.length : 4
      }),
    [
      kind,
      series,
      deploys,
      shownUnit,
      max,
      limit,
      height,
      range,
      from,
      to,
      many
    ]
  );
  const t = nearest(plot.times, useHoverSync().t);
  const read = readouts(plot, t, {
    kind,
    unit: shownUnit,
    head,
    suffix,
    idle: { value, legend: idleLegend },
    peers,
    focus
  });
  return (
    <section
      className={cx(
        "flex min-w-0 flex-col gap-2.5",
        !bare && "rounded-card border border-line bg-canvas px-4 pt-3.5 pb-3"
      )}
      aria-label={title}
    >
      <div className="flex items-baseline justify-between gap-3">
        <h2 className="truncate text-sm font-semibold">
          {title}
          {t != null && (
            <span className="ms-2 text-xs font-normal text-ink-muted">
              {when(plot, t, range)}
            </span>
          )}
        </h2>
        <span className="text-sm font-medium whitespace-nowrap">
          {read.value}
        </span>
      </div>
      <div className="grid grid-cols-[auto_1fr] gap-x-2">
        <Ticks ticks={plot.ticks} height={height} />
        <MetricPlot
          plot={plot}
          height={height}
          title={title}
          range={range}
          focus={focus}
          limit={limit?.label}
          t={t}
        />
        <XLabels xs={plot.xs} />
      </div>
      <ChartLegend rows={read.legend} />
    </section>
  );
};
