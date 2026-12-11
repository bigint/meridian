import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { RANGE_MS } from "@/components/charts/format";
import { ChartGrid } from "@/components/charts/stat-tile";
import type { HistoryPoint } from "@/lib/api/types";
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

// In Unix seconds, as charts take them.
const DAY = 86_400;

// Read from the deployment list, so it counts at most the newest 50.
const DeploysChart = ({ deployments }: { deployments: Deployment[] }) => {
  const { series, total, ok, failed, from, to } = useMemo(() => {
    const now = Date.now() / 1000;
    const today = Math.floor(now / DAY) * DAY;
    const start = today - 29 * DAY;
    const ok = new Map<number, number>();
    const failed = new Map<number, number>();
    let total = 0;
    let okCount = 0;
    let failedCount = 0;
    for (const d of deployments) {
      const at = Date.parse(d.created_at) / 1000;
      if (!(at >= start)) continue;
      const day = Math.floor(at / DAY) * DAY;
      total++;
      if (wentLive(d)) {
        okCount++;
        ok.set(day, (ok.get(day) ?? 0) + 1);
      } else if (d.status === "failed") {
        failedCount++;
        failed.set(day, (failed.get(day) ?? 0) + 1);
      }
    }
    const days = Array.from({ length: 30 }, (_, i) => start + i * DAY);
    const series: ChartSeries[] = [
      {
        key: "ok",
        label: "Went live",
        tone: "green",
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
      from: start,
      to: today + DAY
    };
  }, [deployments]);
  return (
    <Chart
      title="Deploys"
      value={`${total} deploys`}
      legend={{ ok: String(ok), failed: String(failed) }}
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
    const total = live.map(
      ({ d, at }): HistoryPoint => [
        Date.parse(at) / 1000,
        (seconds(d.created_at, at) ?? 0) * 1000
      ]
    );
    // No recorded start means no queue time: a gap, not a 0.
    const queued = live.map(({ d, at }): HistoryPoint => {
      const s = seconds(d.created_at, d.started_at);
      return [Date.parse(at) / 1000, s == null ? null : s * 1000];
    });
    const series: ChartSeries[] = [
      { key: "total", label: "Asked to live", tone: "green", points: total },
      { key: "queued", label: "Queued", tone: "2", points: queued }
    ];
    return {
      series,
      typical: median(live.map(({ d }) => toLive(d, deployments))),
      from: start / 1000
    };
  }, [deployments]);
  const deploys = useMemo(
    () =>
      active?.finished_at
        ? [
            {
              at: Date.parse(active.finished_at) / 1000,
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
      legend={
        typical != null ? { total: `${duration(typical)} median` } : undefined
      }
      kind="line"
      unit="ms"
      series={series}
      deploys={deploys}
      range="30d"
      from={from}
    />
  );
};

export const DeployTrends = ({
  deployments,
  active
}: {
  deployments: Deployment[];
  active: Deployment | null;
}) => {
  return (
    <ChartGrid label="Deploy trends" count={2}>
      <DeploysChart deployments={deployments} />
      <DurationChart deployments={deployments} active={active} />
    </ChartGrid>
  );
};
