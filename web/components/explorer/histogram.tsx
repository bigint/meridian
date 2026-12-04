import { formatAxis, niceMax } from "@/components/charts/format";
import type { QueryResult } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { formatNumber } from "@/lib/text";
import { clock, shortDate } from "@/lib/time";
import { GROUPS, lookOf, STACK, span, stepWords, ticks } from "./model";
import type { Source } from "./mql";

const W = 600;
const H = 88;

const keyOf = (group: string) =>
  group === "debug" ? "bg-mute/55" : lookOf(group).dot;

// Every row the query keeps in the range, one bar per step, stacked by
// level or by status class. A legend entry adds its term to the query.
export const Histogram = ({
  histogram,
  source,
  from,
  to,
  rangeLabel,
  onTerm
}: {
  histogram: QueryResult["histogram"];
  source: Source;
  from: number;
  to: number;
  rangeLabel: string;
  onTerm: (group: string) => void;
}) => {
  // The groups the board names, then any other the answer counts (1xx).
  const seen = new Set(histogram.buckets.flatMap((b) => Object.keys(b.counts)));
  const extra = [...seen].filter((g) => !GROUPS[source].includes(g)).sort();
  const groups = [...GROUPS[source], ...extra];
  const stack = [...STACK[source], ...extra];
  const field = source === "http" ? "status" : "level";
  const totals = Object.fromEntries(
    groups.map((g) => [
      g,
      histogram.buckets.reduce((sum, b) => sum + (b.counts[g] ?? 0), 0)
    ])
  );
  const buckets = histogram.buckets;
  const peak = Math.max(
    0,
    ...buckets.map((b) =>
      Object.values(b.counts).reduce((sum, n) => sum + n, 0)
    )
  );
  const top = niceMax(peak, "count");
  const slot = W / Math.max(buckets.length, 1);
  const width = slot * 0.7;
  const words = source === "http" ? "Requests" : "Log lines";
  const summary = groups.map((g) => `${g} ${totals[g] ?? 0}`).join(", ");

  return (
    <div className="flex flex-col gap-2.5 border-b border-line px-4 pt-3.5 pb-3">
      {/* biome-ignore lint/a11y/useSemanticElements: a row of buttons outside any form, so not a fieldset */}
      <div
        className="flex flex-wrap items-center gap-1"
        role="group"
        aria-label={source === "http" ? "Status classes" : "Levels"}
      >
        {groups.map((g) => (
          <button
            key={g}
            type="button"
            onClick={() => onTerm(g)}
            aria-label={`Add ${field}=${g} to the query, ${formatNumber(totals[g] ?? 0)} in range`}
            data-tooltip={`Add ${field}=${g} to the query`}
            className="inline-flex h-6 cursor-pointer items-center gap-1.5 rounded-md border border-line-strong bg-transparent px-2 text-xs text-ink-muted hover:bg-raised hover:text-ink"
          >
            <i
              className={cx("size-2.5 rounded-sm", keyOf(g))}
              aria-hidden="true"
            />
            {g}{" "}
            <b className="font-semibold text-ink">
              {formatAxis(totals[g] ?? 0, "count")}
            </b>
          </button>
        ))}
        <span className="ms-auto text-xs text-ink-muted">
          One bar per {stepWords(histogram.step)} · {rangeLabel} in UTC
        </span>
      </div>
      <div className="relative pr-11">
        <svg
          viewBox={`0 0 ${W} ${H}`}
          preserveAspectRatio="none"
          className="block h-22 w-full overflow-visible"
          role="img"
          aria-label={`${words} over ${span(from, to)} UTC, stacked by ${source === "http" ? "status" : "level"}: ${summary}`}
        >
          <path data-chart="grid" d={`M0 ${H / 2}H${W}`} />
          {buckets.map((b, i) => {
            let acc = 0;
            const at = new Date(b.t * 1000);
            const said = stack
              .filter((g) => b.counts[g])
              .map((g) => `${g} ${b.counts[g]}`)
              .join(", ");
            return (
              <g key={b.t}>
                <title>{`${shortDate(at)} ${clock(at)} UTC${said ? ` · ${said}` : " · none"}`}</title>
                <rect
                  x={i * slot}
                  y={0}
                  width={slot}
                  height={H}
                  fill="transparent"
                />
                {stack.map((g) => {
                  const n = b.counts[g] ?? 0;
                  // At least a sliver, but never past the top.
                  const h = Math.min(Math.max((n / top) * H, 1.5), H - acc);
                  if (!n || h <= 0) return null;
                  acc += h;
                  return (
                    <rect
                      key={g}
                      x={(i * slot + (slot - width) / 2).toFixed(1)}
                      y={(H - acc).toFixed(1)}
                      width={width.toFixed(1)}
                      height={h.toFixed(1)}
                      fill="currentColor"
                      className={lookOf(g).bar}
                    />
                  );
                })}
              </g>
            );
          })}
          <path data-chart="base" d={`M0 ${H}H${W}`} />
        </svg>
        <div
          className="pointer-events-none absolute top-0 right-0 flex h-22 w-10 flex-col justify-between text-end text-2xs text-ink-muted"
          aria-hidden="true"
        >
          <span className="leading-none">{formatAxis(top, "count")}</span>
          <span className="leading-none">{formatAxis(top / 2, "count")}</span>
          <span className="leading-none">0</span>
        </div>
        <div
          className="flex justify-between pt-1.5 text-2xs/5 text-ink-muted"
          aria-hidden="true"
        >
          {ticks(from, to).map((label, i) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: five evenly spaced times
            <span key={i}>{label}</span>
          ))}
        </div>
      </div>
    </div>
  );
};
