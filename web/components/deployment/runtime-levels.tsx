import type { Dispatch, SetStateAction } from "react";
import { Chart } from "@/components/charts/chart";
import type { Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import type { Level } from "@/components/logs/levels";
import { levelSeries } from "@/components/logs/volume";
import { chipClass } from "@/components/ui/chip";
import { cx } from "@/lib/cx";
import { formatNumber } from "@/lib/text";
import type { Span, useRuntimeLines } from "./use-runtime-lines";

const chartRange: Record<Span, Range> = {
  "15m": "1h",
  "1h": "1h",
  "6h": "6h",
  "24h": "24h",
  "7d": "7d",
  "30d": "30d"
};

const keyTone: Record<string, string> = {
  info: "bg-chart-1",
  debug: "bg-mute",
  warn: "bg-warn",
  error: "bg-bad"
};

export const RuntimeLevels = ({
  first,
  span,
  hide,
  setHide
}: {
  first: ReturnType<typeof useRuntimeLines>["first"];
  span: Span;
  hide: ReadonlySet<Level>;
  setHide: Dispatch<SetStateAction<ReadonlySet<Level>>>;
}) => (
  <HistoryState query={first}>
    {(result) => {
      const { series, totals } = levelSeries(result);
      return (
        <div className="flex flex-col gap-2">
          <Chart
            title="Log lines by level"
            kind="bars"
            unit="count"
            series={series.filter((s) => !hide.has(s.key as Level))}
            range={chartRange[span]}
            from={result.from}
            to={result.to}
            height={56}
            bare
          />
          {/* biome-ignore lint/a11y/useSemanticElements: a group of toggle buttons outside any form, so not a fieldset */}
          <div
            className="flex flex-wrap gap-1.5"
            role="group"
            aria-label="Levels"
          >
            {series.map((s) => (
              <button
                key={s.key}
                type="button"
                className={cx(chipClass(true), "h-6 text-xs")}
                aria-pressed={!hide.has(s.key as Level)}
                onClick={() =>
                  setHide((was) => {
                    const next = new Set(was);
                    if (!next.delete(s.key as Level)) next.add(s.key as Level);
                    return next;
                  })
                }
              >
                <span
                  className={cx(
                    "h-1 w-2.5 rounded-full",
                    keyTone[s.key] ?? "bg-chart-1"
                  )}
                  aria-hidden="true"
                />
                {s.key}{" "}
                <b className="font-semibold text-ink">
                  {formatNumber(totals[s.key] ?? 0)}
                </b>
              </button>
            ))}
          </div>
        </div>
      );
    }}
  </HistoryState>
);
