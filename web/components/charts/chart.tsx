"use client";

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
  W
} from "./draw";
import { RANGE_WORDS, type Range, toneText, type Unit } from "./format";
import { HoverLayer } from "./hover-layer";
import { Legend } from "./stack-bar";
import { useWidth } from "./use-width";
import { useVars } from "./vars";

export type { ChartDeploy, ChartSeries } from "./draw";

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
        !bare && "rounded-card border border-line bg-canvas"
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
