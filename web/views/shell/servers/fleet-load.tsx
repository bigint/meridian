import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { RangePicker } from "@/components/charts/range-picker";
import { ChartGrid } from "@/components/charts/stat-tile";
import { useFleetHour } from "@/components/overview/fleet-now";
import { fleetHost, shortNames } from "@/components/servers/stats";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";

type Server = components["schemas"]["ServerSummary"];

// The read the fleet's load comes from, for the page to wait on too.
export const useFleetLoadRead = (range: Range) => {
  return useQuery(
    queries.historySeries({
      scope: "fleet",
      metrics: "cpu_percent,memory_percent",
      by: "server",
      range
    })
  );
};

// The fleet's CPU and memory over the range: the three busiest servers'
// lines, named as the list names them.
export const FleetLoad = ({
  servers,
  range,
  onRange
}: {
  servers: Server[];
  range: Range;
  onRange: (range: Range) => void;
}) => {
  const fleet = fleetHost(useFleetHour());
  const trend = useFleetLoadRead(range);
  const lines = useMemo(() => {
    const names = shortNames(servers);
    const busiest = (metric: string): ChartSeries[] =>
      (trend.data?.series ?? [])
        .filter((l) => l.metric === metric && l.group !== "other")
        .slice(0, 3)
        .map((l) => ({ ...l, label: names.get(l.group ?? "") ?? l.label }));
    return { cpu: busiest("cpu_percent"), memory: busiest("memory_percent") };
  }, [servers, trend.data]);

  const { coresUsed: used, cores } = fleet;
  const shared = {
    deploys: trend.data?.deploys,
    range,
    from: trend.data?.from,
    to: trend.data?.to
  };
  return (
    <section className="flex flex-col gap-3" aria-labelledby="fleet-load">
      <div className="flex flex-wrap items-center gap-3">
        <h2 id="fleet-load" className="text-sm font-semibold">
          Fleet load
        </h2>
        <RangePicker value={range} onChange={onRange} />
        <span className="text-xs text-ink-muted">
          The three busiest servers
        </span>
      </div>
      <HistoryState query={trend}>
        <ChartGrid label="Fleet load charts">
          <Chart
            title="CPU by server"
            value={
              used != null && cores
                ? `${formatValue((used / cores) * 100, "percent")} now`
                : undefined
            }
            sub={
              used != null && cores
                ? `${used.toFixed(1)} of ≈${cores} cores busy`
                : undefined
            }
            kind="line"
            unit="percent"
            max={100}
            series={lines.cpu}
            {...shared}
          />
          <Chart
            title="Memory by server"
            value={
              fleet.memory != null
                ? `${formatValue(fleet.memory, "bytes")} used`
                : undefined
            }
            sub={
              fleet.memoryTotal != null
                ? `of ≈${formatValue(fleet.memoryTotal, "bytes")}`
                : undefined
            }
            kind="line"
            unit="percent"
            max={100}
            series={lines.memory}
            {...shared}
          />
        </ChartGrid>
      </HistoryState>
    </section>
  );
};
