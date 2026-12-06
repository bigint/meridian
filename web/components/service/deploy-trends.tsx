import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import {
  type Better,
  deltaOf,
  formatValue,
  RANGE_MS,
  RANGES,
  type Range,
  type Unit
} from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { Card, CardHeader } from "@/components/ui/card";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { timeAgoInWords } from "@/lib/time";
import { shortId } from "@/lib/uuid";
import {
  type Deployment,
  duration,
  liveAt,
  seconds,
  wentLive
} from "./deployment";
import { type Summary, type Tile, tileOf } from "./metric-series";
import { WindowNote, windowOf } from "./window";

const DAY = 86_400_000;

// The deploys of the last 30 days, a bar a day: those that went live
// (still active or since replaced) and those that failed. Read from the
// deployment list, so it counts at most the newest 50.
const DeploysChart = ({ deployments }: { deployments: Deployment[] }) => {
  const { series, total, ok, failed, cancelled, from, to } = useMemo(() => {
    const now = Date.now();
    const today = Math.floor(now / DAY) * DAY;
    const start = today - 29 * DAY;
    const ok = new Map<number, number>();
    const failed = new Map<number, number>();
    let total = 0;
    let okCount = 0;
    let failedCount = 0;
    let cancelledCount = 0;
    for (const d of deployments) {
      const at = Date.parse(d.created_at);
      if (!(at >= start)) continue;
      const day = Math.floor(at / DAY) * DAY;
      total++;
      if (wentLive(d)) {
        okCount++;
        ok.set(day, (ok.get(day) ?? 0) + 1);
      } else if (d.status === "failed") {
        failedCount++;
        failed.set(day, (failed.get(day) ?? 0) + 1);
      } else if (d.status === "cancelled") {
        cancelledCount++;
      }
    }
    const days = Array.from({ length: 30 }, (_, i) => start + i * DAY);
    const series: ChartSeries[] = [
      {
        key: "ok",
        label: "Went live",
        tone: "ok",
        points: days.map((t) => [t, ok.get(t) ?? 0])
      },
      {
        key: "failed",
        label: "Failed",
        tone: "bad",
        points: days.map((t) => [t, failed.get(t) ?? 0])
      }
    ];
    return {
      series,
      total,
      ok: okCount,
      failed: failedCount,
      cancelled: cancelledCount,
      from: start,
      to: today + DAY
    };
  }, [deployments]);
  return (
    <Chart
      title="Deploys"
      value={`${total} in 30 days`}
      sub={`${ok} went live · ${failed} failed · ${cancelled} cancelled`}
      kind="bars"
      unit="count"
      series={series}
      range="30d"
      from={from}
      to={to}
    />
  );
};

// How long each deploy of the last 30 days took, from being asked for to
// being live, and how much of that it waited in the queue.
const DurationChart = ({
  deployments,
  active
}: {
  deployments: Deployment[];
  active: Deployment | null;
}) => {
  const { series, median, from } = useMemo(() => {
    const start = Date.now() - RANGE_MS["30d"];
    const live = deployments
      .map((d) => ({ d, at: liveAt(d, deployments) }))
      .filter(
        (x): x is { d: Deployment; at: string } =>
          x.at != null && Date.parse(x.at) >= start
      )
      .reverse();
    const total = live.map(({ d, at }) => [
      at,
      (seconds(d.created_at, at) ?? 0) * 1000
    ]);
    // A deploy with no start recorded has no queue time: a gap, not a 0.
    const queued = live.map(({ d, at }) => {
      const s = seconds(d.created_at, d.started_at);
      return [at, s == null ? null : s * 1000];
    });
    const sorted = live
      .map(({ d, at }) => seconds(d.created_at, at) ?? 0)
      .sort((a, b) => a - b);
    // With an even count, the mean of the two in the middle.
    const mid = Math.floor(sorted.length / 2);
    const median =
      sorted.length === 0
        ? null
        : sorted.length % 2 === 1
          ? sorted[mid]
          : ((sorted[mid - 1] ?? 0) + (sorted[mid] ?? 0)) / 2;
    const series: ChartSeries[] = [
      { key: "total", label: "Asked to live", tone: "1", points: total },
      { key: "queued", label: "Queued", tone: "2", points: queued }
    ];
    return { series, median: median ?? null, from: start };
  }, [deployments]);
  const took = active ? seconds(active.created_at, active.finished_at) : null;
  const deploys = useMemo(
    () =>
      active?.finished_at
        ? [
            {
              at: active.finished_at,
              label: `#${shortId(active.id)}`,
              deployment_id: active.id
            }
          ]
        : undefined,
    [active]
  );
  return (
    <Chart
      title="Deploy duration"
      value={duration(took)}
      sub={`asked to live${median != null ? ` · median ${duration(median)}` : ""}`}
      kind="line"
      unit="ms"
      series={series}
      deploys={deploys}
      range="30d"
      from={from}
    />
  );
};

// The shortest range that reaches back to a time.
const rangeSince = (time: string): Range => {
  const age = Date.now() - Date.parse(time);
  return RANGES.find((r) => RANGE_MS[r] >= age) ?? "30d";
};

type Figure = {
  label: string;
  unit: Unit;
  now: number | null;
  before: number | null;
  spark: Tile["spark"];
  tone: "bad" | "1" | "2" | "3";
  // Which way a change is good: down for errors and latency, else none.
  better: Better;
  // A change as a share of before (traffic), not in the figure's unit.
  relative?: boolean;
};

// The minutes a deployment's rows cover within a range: from when it went
// live (or the range's start) to when it was replaced (or now).
const minutesLive = (
  since: string,
  until: string | null,
  // The answer's start, Unix seconds: the range's, or later when the
  // table keeps less.
  from: number
): number => {
  const now = Date.now();
  const start = Math.max(Date.parse(since), from * 1000);
  const end = until ? Date.parse(until) : now;
  return Math.max((end - start) / 60_000, 1);
};

// When the deployment before the active one went live, or was asked for
// when that isn't known.
const previousLiveOf = (
  previous: Deployment | null,
  deployments: Deployment[]
): string | null =>
  previous ? (liveAt(previous, deployments) ?? previous.created_at) : null;

// What Since this deploy reads: the active deployment's figures since it
// went live and the previous one's over its run. The tab waits for both, so
// the card doesn't grow and push the list down when they land.
const useSinceDeployReads = (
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

// The reads the Deployments tab waits on before it shows.
export const useDeployTrendsReads = (
  deployments: Deployment[],
  active: Deployment | null,
  previous: Deployment | null
) => {
  return useSinceDeployReads(
    active,
    previous,
    previousLiveOf(previous, deployments)
  );
};

// Since this deploy: the active deployment's error rate, latency, traffic
// and memory so far, beside the deployment before it over its own run.
// Requests are its average a minute over that time: its requests divided
// by the minutes it has been live.
const SinceDeploy = ({
  active,
  previous,
  previousLive
}: {
  active: Deployment;
  previous: Deployment | null;
  // When previous went live, or was asked for when that isn't known.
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
            const perMin = (s: Summary | undefined, d: Deployment | null) => {
              const count = tileOf(s, "requests")?.value;
              if (count == null || !d || !s) return null;
              if (d === active)
                return count / minutesLive(activeLive, null, s.from);
              if (!previousLive) return null;
              return (
                count /
                minutesLive(previousLive, d.finished_at ?? activeLive, s.from)
              );
            };
            const figures: Figure[] = [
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
                unit: "per_min",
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
            const notes = windowOf(activeRange, summary).notes;
            for (const n of windowOf(previousRange, before).notes) {
              if (!notes.includes(n)) notes.push(n);
            }
            return (
              <div className="flex flex-col gap-3">
                <div className="grid grid-cols-2 gap-4">
                  {figures.map((f) => {
                    const delta = deltaOf(f.now, f.before, {
                      unit: f.unit,
                      better: f.better,
                      relative: f.relative
                    });
                    return (
                      <div
                        key={f.label}
                        className="flex min-w-0 flex-col gap-1"
                      >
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
                        <Sparkline
                          points={f.spark}
                          tone={f.tone}
                          className="block h-6 w-full"
                        />
                        {previous && (
                          <span className="text-xs text-ink-muted">
                            #{shortId(previous.id)}:{" "}
                            {formatValue(f.before, f.unit)}
                          </span>
                        )}
                      </div>
                    );
                  })}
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

// The Deployments tab's trends: deploys a day, how long they take, and how
// the active deployment compares with the one before.
export const DeployTrends = ({
  deployments,
  active,
  previous
}: {
  deployments: Deployment[];
  active: Deployment | null;
  previous: Deployment | null;
}) => {
  return (
    <section
      className="grid grid-cols-auto-md gap-4"
      aria-label="Deploy trends"
    >
      <DeploysChart deployments={deployments} />
      <DurationChart deployments={deployments} active={active} />
      {active && (
        <SinceDeploy
          active={active}
          previous={previous}
          previousLive={previousLiveOf(previous, deployments)}
        />
      )}
    </section>
  );
};
