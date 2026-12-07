import { useQuery } from "@tanstack/react-query";
import { RANGE_NOTE, type Range } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { RangePicker } from "@/components/charts/range-picker";
import type { RecentDeployment } from "@/components/overview/figures";
import { FleetCharts } from "@/components/overview/fleet-charts";
import { FleetTiles } from "@/components/overview/fleet-tiles";
import { queries } from "@/lib/api/queries";

const FLEET_METRICS =
  "requests,errors_4xx,errors_5xx,p50,p95,p99,cpu_percent,memory,memory_percent";

export const useFleetHistory = (range: Range) => {
  const summary = useQuery(queries.historySummary({ scope: "fleet", range }));
  // While ClickHouse is down, the other history reads wait rather than each fail.
  const on = { enabled: historyCode(summary.error) === null };
  const series = useQuery({
    ...queries.historySeries({ scope: "fleet", metrics: FLEET_METRICS, range }),
    ...on
  });
  const byServer = useQuery({
    ...queries.historySeries({
      scope: "fleet",
      metrics: "cpu_percent",
      by: "server",
      range
    }),
    ...on
  });
  return { summary, series, byServer };
};

export const FleetHistory = ({
  range,
  setRange,
  history: { summary, series, byServer },
  deployments
}: {
  range: Range;
  setRange: (range: Range) => void;
  history: ReturnType<typeof useFleetHistory>;
  deployments: RecentDeployment[] | undefined;
}) => {
  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
      </div>
      <HistoryState query={summary}>
        {(data) => (
          <FleetTiles
            range={range}
            summary={data}
            series={series.data}
            deployments={deployments}
          />
        )}
      </HistoryState>
      <HistoryState query={series}>
        {(data) => (
          <FleetCharts
            range={range}
            series={data}
            byServer={byServer.data}
            summary={summary.data}
          />
        )}
      </HistoryState>
    </>
  );
};
