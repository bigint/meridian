import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { RANGE_MS } from "@/components/charts/format";
import { shortId } from "@/lib/uuid";
import {
  type Deployment,
  duration,
  liveAt,
  median,
  seconds,
  toLive,
  took,
  wentLive
} from "./deployment";
import { SinceDeploy, useSinceDeployReads } from "./since-deploy";

const DAY = 86_400_000;

// Read from the deployment list, so it counts at most the newest 50.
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

const DurationChart = ({
  deployments,
  active
}: {
  deployments: Deployment[];
  active: Deployment | null;
}) => {
  const { series, typical, from } = useMemo(() => {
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
    // No recorded start means no queue time: a gap, not a 0.
    const queued = live.map(({ d, at }) => {
      const s = seconds(d.created_at, d.started_at);
      return [at, s == null ? null : s * 1000];
    });
    const series: ChartSeries[] = [
      { key: "total", label: "Asked to live", tone: "1", points: total },
      { key: "queued", label: "Queued", tone: "2", points: queued }
    ];
    return {
      series,
      typical: median(live.map(({ d }) => toLive(d, deployments))),
      from: start
    };
  }, [deployments]);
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
      value={duration(active ? took(active) : null)}
      sub={`asked to live${typical != null ? ` · median ${duration(typical)}` : ""}`}
      kind="line"
      unit="ms"
      series={series}
      deploys={deploys}
      range="30d"
      from={from}
    />
  );
};

const previousLiveOf = (
  previous: Deployment | null,
  deployments: Deployment[]
): string | null =>
  previous ? (liveAt(previous, deployments) ?? previous.created_at) : null;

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
