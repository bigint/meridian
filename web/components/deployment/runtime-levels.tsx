import type { Dispatch, SetStateAction } from "react";
import { Chart } from "@/components/charts/chart";
import { RANGE_MS, RANGES, type Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import type { Level } from "@/components/logs/levels";
import { levelSeries } from "@/components/logs/volume";
import { chipClass } from "@/components/ui/chip";
import { cx } from "@/lib/cx";
import { formatNumber } from "@/lib/text";
import type { useRuntimeLines } from "./use-runtime-lines";

// The chart's labels follow the nearest range at least as long as the deployment's life.
const chartRange = (seconds: number): Range =>
  RANGES.find((r) => RANGE_MS[r] >= seconds * 1000) ?? "30d";

const keyTone: Record<Level, string> = {
  info: "bg-chart-1",
  debug: "bg-mute",
  warn: "bg-warn",
  error: "bg-bad"
};

export const RuntimeLevels = ({
  first,
  seconds,
  hide,
  setHide
}: {
  first: ReturnType<typeof useRuntimeLines>["first"];
  seconds: number;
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
            range={chartRange(seconds)}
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
            {series.map((s) => {
              const level = s.key as Level;
              return (
                <button
                  key={level}
                  type="button"
                  className={cx(chipClass(true), "h-6 text-xs")}
                  aria-pressed={!hide.has(level)}
                  onClick={() =>
                    setHide((was) => {
                      const next = new Set(was);
                      if (!next.delete(level)) next.add(level);
                      return next;
                    })
                  }
                >
                  <span
                    className={cx("h-1 w-2.5 rounded-full", keyTone[level])}
                    aria-hidden="true"
                  />
                  {level}{" "}
                  <b className="font-semibold text-ink">
                    {formatNumber(totals[level] ?? 0)}
                  </b>
                </button>
              );
            })}
          </div>
        </div>
      );
    }}
  </HistoryState>
);
