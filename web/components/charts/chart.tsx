import { useMemo } from "react";
import { cx } from "@/lib/cx";
import { DeployTag } from "./deploy-tag";
import {
  type ChartDeploy,
  type ChartKind,
  type ChartSeries,
  draw,
  isUnit,
  layTags,
  NO_DEPLOYS,
  type Plot
} from "./draw";
import type { Range, Unit } from "./format";
import { HoverLayer } from "./hover-layer";
import { PlotSvg } from "./plot-svg";
import { Legend } from "./stack-bar";
import { useWidth } from "./use-width";
import { useVars } from "./vars";

export type { ChartDeploy, ChartSeries } from "./draw";

const ChartHead = ({
  title,
  value,
  sub,
  plot,
  bare
}: {
  title: string;
  value?: React.ReactNode;
  sub?: React.ReactNode;
  plot: Plot;
  bare: boolean;
}) => (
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
);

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
  unit?: Unit;
  max?: number;
  limit?: { value: number; label: string };
  height?: number;
  bare?: boolean;
  range: Range;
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
        !bare && "rounded-card border border-line bg-canvas"
      )}
    >
      <ChartHead
        title={title}
        value={value}
        sub={sub}
        plot={plot}
        bare={bare}
      />
      <div className={bare ? "pt-3" : "px-4 pt-4 pb-3.5"}>
        <div ref={frame} className="relative pr-14.5">
          <div ref={area} className="relative">
            <PlotSvg plot={plot} height={H} title={title} range={range} />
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
