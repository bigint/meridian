import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import {
  as,
  change,
  type HistorySeries,
  type HistoryTile,
  latest,
  lineOf,
  tileOf
} from "@/components/charts/history";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { NoValue } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import { hostNow } from "./stats";

const HOST =
  "cpu_percent,cpu,memory_percent,memory,load1,disk_used,network_rx,network_tx,disk_read,disk_write,requests";

const useHost = (id: string, range: Range) => {
  return useQuery(
    queries.historySeries({ scope: "server", id, metrics: HOST, range })
  );
};

export const useHostReads = (id: string, range: Range) => {
  return [
    useHost(id, range),
    useQuery(queries.historySummary({ scope: "server", id, range }))
  ];
};

export const HostTiles = ({ id, range }: { id: string; range: Range }) => {
  const host = useHost(id, range);
  const summary = useQuery(
    queries.historySummary({ scope: "server", id, range })
  );
  // The charts say when history is unavailable; the tiles stay quiet.
  if (historyCode(host.error)) return null;
  return (
    <HistoryState query={host}>
      {(series) => {
        const h = hostNow(series);
        const cpu = tileOf(summary.data, "cpu");
        const memory = tileOf(summary.data, "memory");
        const rx = latest(lineOf(series, "network_rx")?.points);
        const tx = latest(lineOf(series, "network_tx")?.points);
        return (
          <StatGrid label="Host summary">
            <StatTile
              label="CPU"
              value={formatValue(h.cpuPercent, "percent")}
              delta={change(cpu)}
            />
            <StatTile
              label="Memory"
              value={formatValue(h.memory, "bytes")}
              delta={change(memory)}
            />
            <StatTile
              label="Load"
              value={h.load != null ? h.load.toFixed(2) : <NoValue />}
            />
            <StatTile label="Disk" value={formatValue(h.disk, "bytes")} />
            <StatTile
              label="Network"
              value={
                rx != null || tx != null ? (
                  formatValue((rx ?? 0) + (tx ?? 0), "bytes/s")
                ) : (
                  <NoValue />
                )
              }
            />
          </StatGrid>
        );
      }}
    </HistoryState>
  );
};

export const HostCharts = ({ id, range }: { id: string; range: Range }) => {
  const host = useHost(id, range);
  return (
    <HistoryState query={host}>
      {(series) => <HostChartGrid series={series} range={range} />}
    </HistoryState>
  );
};

// One green line, or green and blue for a pair.
const useHostLines = (series: HistorySeries) => {
  return useMemo(() => {
    const one = (metric: string, label: string) =>
      as(lineOf(series, metric), label, "green");
    return {
      cpu: one("cpu_percent", "CPU"),
      memory: one("memory", "Memory"),
      load: one("load1", "Load"),
      io: [
        ...as(lineOf(series, "disk_write"), "Write", "green"),
        ...as(lineOf(series, "disk_read"), "Read", "blue")
      ],
      network: [
        ...as(lineOf(series, "network_tx"), "Out", "green"),
        ...as(lineOf(series, "network_rx"), "In", "blue")
      ],
      disk: one("disk_used", "Disk")
    };
  }, [series]);
};

const HostChartGrid = ({
  series,
  range
}: {
  series: HistorySeries;
  range: Range;
}) => {
  const h = hostNow(series);
  const lines = useHostLines(series);
  const memoryLimit = useMemo(
    () =>
      h.memoryTotal != null
        ? {
            value: h.memoryTotal,
            label: "Total"
          }
        : undefined,
    [h.memoryTotal]
  );
  const shared = {
    range,
    from: series.from,
    to: series.to
  };
  return (
    <section className="grid grid-cols-auto-md gap-4" aria-label="Host charts">
      <Chart
        title="CPU"
        value={formatValue(h.cpuPercent, "percent")}
        kind="area"
        unit="percent"
        max={100}
        series={lines.cpu}
        {...shared}
      />
      <Chart
        title="Memory"
        value={formatValue(h.memory, "bytes")}
        kind="area"
        unit="bytes"
        limit={memoryLimit}
        series={lines.memory}
        {...shared}
      />
      <Chart
        title="Load"
        value={h.load != null ? h.load.toFixed(2) : undefined}
        kind="line"
        unit="load"
        series={lines.load}
        {...shared}
      />
      <Chart
        title="Disk I/O"
        kind="line"
        unit="bytes/s"
        series={lines.io}
        {...shared}
      />
      <Chart
        title="Network"
        kind="line"
        unit="bytes/s"
        series={lines.network}
        {...shared}
      />
      <Chart
        title="Disk usage"
        value={formatValue(h.disk, "bytes")}
        kind="area"
        unit="bytes"
        series={h.disk == null ? NO_LINES : lines.disk}
        range={range}
        from={series.from}
        to={series.to}
      />
    </section>
  );
};

const NO_LINES: ChartSeries[] = [];

export const TrafficCard = ({ id, range }: { id: string; range: Range }) => {
  const host = useHost(id, range);
  const summary = useQuery(
    queries.historySummary({ scope: "server", id, range })
  );
  return (
    <Card>
      <CardHeader title="Traffic through this server">
        <span className="text-xs font-normal text-ink-muted">{range}</span>
      </CardHeader>
      <CardBody>
        <HistoryState query={summary}>
          {(data) => {
            const tile = (key: HistoryTile["key"]) => tileOf(data, key);
            const requests = lineOf(host.data, "requests");
            return (
              <>
                <div className="grid grid-cols-3 gap-4">
                  <Figure
                    label="Requests"
                    value={formatValue(
                      tile("requests")?.value ?? null,
                      "count"
                    )}
                  />
                  <Figure
                    label="p95"
                    value={formatValue(tile("p95")?.value ?? null, "ms")}
                  />
                  <Figure
                    label="5xx"
                    value={formatValue(
                      tile("error_rate")?.value ?? null,
                      "percent"
                    )}
                  />
                </div>
                {requests && (
                  <Sparkline
                    points={requests.points}
                    className="block h-10 w-full"
                    label="Requests per minute through this server over the selected range"
                  />
                )}
              </>
            );
          }}
        </HistoryState>
      </CardBody>
    </Card>
  );
};

const Figure = ({ label, value }: { label: string; value: string }) => {
  return (
    <div>
      <div className="text-xs text-ink-muted">{label}</div>
      <div className="text-lg font-semibold tracking-tight">{value}</div>
    </div>
  );
};
