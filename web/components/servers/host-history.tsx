import { useQuery } from "@tanstack/react-query";
import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { deltaOf, formatValue, type Range } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { NoValue } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { hostNow, latest, lineOf } from "./stats";

type Series = components["schemas"]["HistorySeries"];

// What one server's page asks the history for: its host's lines.
const HOST =
  "cpu_percent,cpu,memory_percent,memory,load1,disk_used,network_rx,network_tx,disk_read,disk_write,requests";

const useHost = (id: string, range: Range) => {
  return useQuery(
    queries.historySeries({ scope: "server", id, metrics: HOST, range })
  );
};

// Every read a server's overview makes, for the page to wait on: its
// panels show together, once all have answered.
export const useHostReads = (id: string, range: Range) => {
  return [
    useHost(id, range),
    useQuery(queries.historySummary({ scope: "server", id, range }))
  ];
};

// The host's key figures over the range, each with its sparkline.
export const HostTiles = ({ id, range }: { id: string; range: Range }) => {
  const host = useHost(id, range);
  const summary = useQuery(
    queries.historySummary({ scope: "server", id, range })
  );
  // The charts say when history is unavailable; the tiles stay quiet then.
  if (historyCode(host.error)) return null;
  return (
    <HistoryState query={host}>
      {(series) => {
        const h = hostNow(series);
        const tile = (key: string) =>
          summary.data?.tiles.find((t) => t.key === key);
        const cpu = tile("cpu");
        const memory = tile("memory");
        const rx = latest(lineOf(series, "network_rx"));
        const tx = latest(lineOf(series, "network_tx"));
        return (
          <StatGrid label="Host summary">
            <StatTile
              label="CPU"
              value={formatValue(h.cpuPercent, "percent")}
              delta={deltaOf(cpu?.value, cpu?.previous, { unit: "cores" })}
              spark={h.cpuLine?.points}
              note={
                h.cores != null && h.coresUsed != null
                  ? `${h.coresUsed.toFixed(1)} of ≈${h.cores} cores · change: average vs. previous ${range}`
                  : `change: average vs. previous ${range}`
              }
            />
            <StatTile
              label="Memory"
              value={formatValue(h.memory, "bytes")}
              delta={deltaOf(memory?.value, memory?.previous, {
                unit: "bytes"
              })}
              spark={lineOf(series, "memory_percent")?.points}
              tone="3"
              note={
                h.memoryPercent != null && h.memoryTotal != null
                  ? `${Math.round(h.memoryPercent)}% of ≈${formatValue(h.memoryTotal, "bytes")}`
                  : undefined
              }
            />
            <StatTile
              label="Load"
              value={h.load != null ? h.load.toFixed(2) : <NoValue />}
              spark={lineOf(series, "load1")?.points}
              tone="2"
              note={h.cores != null ? `1 min · ≈${h.cores} cores` : "1 min"}
            />
            <StatTile
              label="Disk"
              value={formatValue(h.disk, "bytes")}
              spark={
                h.disk == null ? undefined : lineOf(series, "disk_used")?.points
              }
              tone="3"
              note="Used"
            />
            <StatTile
              label="Network"
              value={
                rx != null || tx != null ? (
                  formatValue((rx ?? 0) + (tx ?? 0), "bytes_per_s")
                ) : (
                  <NoValue />
                )
              }
              spark={lineOf(series, "network_tx")?.points}
              note={`${formatValue(tx, "bytes_per_s")} out · ${formatValue(rx, "bytes_per_s")} in`}
            />
          </StatGrid>
        );
      }}
    </HistoryState>
  );
};

// The host's charts, with the deploys to this server marked.
export const HostCharts = ({ id, range }: { id: string; range: Range }) => {
  const host = useHost(id, range);
  return (
    <HistoryState query={host}>
      {(series) => <HostChartGrid series={series} range={range} />}
    </HistoryState>
  );
};

// The lines each chart draws, built once per read so the charts' own memo
// holds across renders.
const useHostLines = (series: Series) => {
  return useMemo(() => {
    const pick = (...metrics: string[]): ChartSeries[] =>
      metrics.flatMap((m) => {
        const line = lineOf(series, m);
        return line ? [line] : [];
      });
    return {
      cpu: pick("cpu_percent"),
      memory: pick("memory").map((l) => ({ ...l, tone: "3" as const })),
      load: pick("load1"),
      io: pick("disk_write", "disk_read"),
      network: pick("network_tx", "network_rx"),
      disk: pick("disk_used").map((l) => ({ ...l, tone: "2" as const }))
    };
  }, [series]);
};

const HostChartGrid = ({ series, range }: { series: Series; range: Range }) => {
  const h = hostNow(series);
  const lines = useHostLines(series);
  const memoryLimit = useMemo(
    () =>
      h.memoryTotal != null
        ? {
            value: h.memoryTotal,
            label: `≈${formatValue(h.memoryTotal, "bytes")} total`
          }
        : undefined,
    [h.memoryTotal]
  );
  const shared = {
    deploys: series.deploys,
    range,
    from: series.from,
    to: series.to
  };
  return (
    <section className="grid grid-cols-auto-md gap-4" aria-label="Host charts">
      <Chart
        title="CPU"
        value={formatValue(h.cpuPercent, "percent")}
        sub={
          h.cores != null && h.coresUsed != null
            ? `${h.coresUsed.toFixed(1)} of ≈${h.cores} cores`
            : undefined
        }
        kind="area"
        unit="percent"
        max={100}
        series={lines.cpu}
        {...shared}
      />
      <Chart
        title="Memory"
        value={formatValue(h.memory, "bytes")}
        sub={
          h.memoryTotal != null
            ? `of ≈${formatValue(h.memoryTotal, "bytes")}`
            : undefined
        }
        kind="area"
        unit="bytes"
        limit={memoryLimit}
        series={lines.memory}
        {...shared}
      />
      <Chart
        title="Load"
        value={h.load != null ? h.load.toFixed(2) : undefined}
        sub={h.cores != null ? `1 min · ≈${h.cores} cores` : "1 min"}
        kind="line"
        unit="load"
        series={lines.load}
        {...shared}
      />
      <Chart
        title="Container disk I/O"
        value={`${formatValue(latest(lineOf(series, "disk_write")), "bytes_per_s")} write`}
        sub={`${formatValue(latest(lineOf(series, "disk_read")), "bytes_per_s")} read`}
        kind="line"
        unit="bytes_per_s"
        series={lines.io}
        {...shared}
      />
      <Chart
        title="Network"
        value={`${formatValue(latest(lineOf(series, "network_tx")), "bytes_per_s")} out`}
        sub={`${formatValue(latest(lineOf(series, "network_rx")), "bytes_per_s")} in`}
        kind="line"
        unit="bytes_per_s"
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

// What the proxy on this server carried over the range.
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
            const tile = (key: string) => data.tiles.find((t) => t.key === key);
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
