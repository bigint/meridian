import { useQuery } from "@tanstack/react-query";
import {
  type Better,
  deltaOf,
  formatValue,
  RANGE_MS,
  RANGES,
  type Range,
  type Unit
} from "@/components/charts/format";
import {
  type HistorySummary,
  type HistoryTile,
  tileOf
} from "@/components/charts/history";
import { HistoryState } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { Card, CardHeader } from "@/components/ui/card";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { timeAgoInWords } from "@/lib/time";
import { shortId } from "@/lib/uuid";
import type { Deployment } from "./deployment";
import { WindowNote, windowOf } from "./window";

const rangeSince = (time: string): Range => {
  const age = Date.now() - Date.parse(time);
  return RANGES.find((r) => RANGE_MS[r] >= age) ?? "30d";
};

type Figure = {
  label: string;
  unit: Unit;
  now: number | null;
  before: number | null;
  spark: HistoryTile["spark"];
  tone: "bad" | "1" | "2" | "3";
  better: Better;
  relative?: boolean;
};

const minutesLive = (
  since: string,
  until: string | null,
  // Later than the range's start when the table keeps less.
  from: number
): number => {
  const now = Date.now();
  const start = Math.max(Date.parse(since), from * 1000);
  const end = until ? Date.parse(until) : now;
  return Math.max((end - start) / 60_000, 1);
};

// The tab waits for both so the card doesn't push the list down.
export const useSinceDeployReads = (
  active: Deployment | null,
  previous: Deployment | null,
  previousLive: string | null
) => {
  const activeLive = active ? (active.finished_at ?? active.created_at) : null;
  const activeRange = activeLive ? rangeSince(activeLive) : "1h";
  const previousRange = previousLive ? rangeSince(previousLive) : activeRange;
  const now = useQuery({
    ...queries.historySummary({
      scope: "deployment",
      id: active?.id ?? "",
      range: activeRange
    }),
    enabled: active != null
  });
  const then = useQuery({
    ...queries.historySummary({
      scope: "deployment",
      id: previous?.id ?? "",
      range: previousRange
    }),
    enabled: active != null && previous != null
  });
  return [now, then] as const;
};

const sinceFigures = ({
  summary,
  before,
  active,
  previous,
  activeLive,
  previousLive
}: {
  summary: HistorySummary;
  before: HistorySummary | undefined;
  active: Deployment;
  previous: Deployment | null;
  activeLive: string;
  previousLive: string | null;
}): Figure[] => {
  const perMin = (s: HistorySummary | undefined, d: Deployment | null) => {
    const count = tileOf(s, "requests")?.value;
    if (count == null || !d || !s) return null;
    if (d === active) return count / minutesLive(activeLive, null, s.from);
    if (!previousLive) return null;
    return (
      count / minutesLive(previousLive, d.finished_at ?? activeLive, s.from)
    );
  };
  return [
    {
      label: "Error rate",
      unit: "percent",
      now: tileOf(summary, "error_rate")?.value ?? null,
      before: tileOf(before, "error_rate")?.value ?? null,
      spark: tileOf(summary, "error_rate")?.spark ?? [],
      tone: "bad",
      better: "down"
    },
    {
      label: "p95 latency",
      unit: "ms",
      now: tileOf(summary, "p95")?.value ?? null,
      before: tileOf(before, "p95")?.value ?? null,
      spark: tileOf(summary, "p95")?.spark ?? [],
      tone: "1",
      better: "down"
    },
    {
      label: "Requests, avg while live",
      unit: "req/min",
      now: perMin(summary, active),
      before: perMin(before, previous),
      spark: tileOf(summary, "requests")?.spark ?? [],
      tone: "2",
      better: "none",
      relative: true
    },
    {
      label: "Memory",
      unit: "bytes",
      now: tileOf(summary, "memory")?.value ?? null,
      before: tileOf(before, "memory")?.value ?? null,
      spark: tileOf(summary, "memory")?.spark ?? [],
      tone: "3",
      better: "none"
    }
  ];
};

const FigureCell = ({
  f,
  previous
}: {
  f: Figure;
  previous: Deployment | null;
}) => {
  const delta = deltaOf(f.now, f.before, {
    unit: f.unit,
    better: f.better,
    relative: f.relative
  });
  return (
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex items-center justify-between gap-2">
        <span className="truncate text-xs font-medium text-ink-muted">
          {f.label}
        </span>
        {delta && (
          <span
            className={cx(
              "shrink-0 text-xs font-medium",
              delta.tone === "good"
                ? "text-ok"
                : delta.tone === "bad"
                  ? "text-bad"
                  : "text-ink-muted"
            )}
          >
            {delta.text}
          </span>
        )}
      </div>
      <span className="text-lg/6 font-semibold">
        {formatValue(f.now, f.unit)}
      </span>
      <Sparkline points={f.spark} tone={f.tone} className="block h-6 w-full" />
      {previous && (
        <span className="text-xs text-ink-muted">
          #{shortId(previous.id)}: {formatValue(f.before, f.unit)}
        </span>
      )}
    </div>
  );
};

// Requests are a per-minute average over the time it has been live.
export const SinceDeploy = ({
  active,
  previous,
  previousLive
}: {
  active: Deployment;
  previous: Deployment | null;
  previousLive: string | null;
}) => {
  const activeLive = active.finished_at ?? active.created_at;
  const activeRange = rangeSince(activeLive);
  const previousRange = previousLive ? rangeSince(previousLive) : activeRange;
  const [now, then] = useSinceDeployReads(active, previous, previousLive);
  const age = timeAgoInWords(
    new Date(active.finished_at ?? active.created_at),
    new Date()
  );
  return (
    <Card
      as="section"
      className="flex min-w-0 flex-col"
      aria-labelledby="since-deploy"
    >
      <CardHeader id="since-deploy" title="Since this deploy">
        <span className="text-xs font-normal text-ink-muted">
          {age} of #{shortId(active.id)}
          {previous && ` vs. #${shortId(previous.id)} over its run`}
        </span>
      </CardHeader>
      <div className="p-4">
        <HistoryState query={now}>
          {(summary) => {
            const before = then.data;
            const figures = sinceFigures({
              summary,
              before,
              active,
              previous,
              activeLive,
              previousLive
            });
            const notes = windowOf(activeRange, summary).notes;
            for (const n of windowOf(previousRange, before).notes) {
              if (!notes.includes(n)) notes.push(n);
            }
            return (
              <div className="flex flex-col gap-3">
                <div className="grid grid-cols-2 gap-4">
                  {figures.map((f) => (
                    <FigureCell key={f.label} f={f} previous={previous} />
                  ))}
                </div>
                <WindowNote window={{ notes }} />
              </div>
            );
          }}
        </HistoryState>
      </div>
    </Card>
  );
};
