import { useMemo } from "react";
import { Chart } from "@/components/charts/chart";
import type { Range } from "@/components/charts/format";
import {
  as,
  latencySeries,
  lineOf,
  statusSeries
} from "@/components/charts/history";
import { ChartGrid } from "@/components/charts/stat-tile";
import type { HistorySeries } from "@/lib/api/types";
import { byReplica, counts, marks } from "./metric-series";

// focus is undefined for the summed view, null in the replica view with none picked.
export const MetricCharts = ({
  data,
  replicas,
  focus,
  range
}: {
  data: HistorySeries;
  replicas: HistorySeries | undefined;
  focus: string | null | undefined;
  range: Range;
}) => {
  const deploys = useMemo(() => marks(data), [data]);
  const sets = useMemo(
    () => ({
      cpu: as(lineOf(data, "cpu"), "CPU", "green"),
      memory: as(lineOf(data, "memory"), "Memory", "green"),
      network: [
        ...as(lineOf(data, "network_tx"), "Out", "green"),
        ...as(lineOf(data, "network_rx"), "In", "blue")
      ],
      requests: statusSeries(data),
      errors: as(lineOf(data, "error_rate"), "5xx", "bad"),
      latency: latencySeries(data)
    }),
    [data]
  );
  const each = useMemo(
    () =>
      replicas && {
        cpu: byReplica(replicas, "cpu"),
        memory: byReplica(replicas, "memory"),
        network: byReplica(replicas, "network_tx")
      },
    [replicas]
  );
  const common = { deploys, range, from: data.from, to: data.to };
  const split = focus !== undefined && each && replicas;
  const many = split ? { focus, from: replicas.from, to: replicas.to } : null;
  const requestsIdle = useMemo(() => counts(data), [data]);

  return (
    <ChartGrid label="Service charts" count={6}>
      {many && each ? (
        <>
          <Chart
            title="CPU"
            kind="line"
            unit="cores"
            series={each.cpu}
            {...common}
            {...many}
          />
          <Chart
            title="Memory"
            kind="line"
            unit="bytes"
            series={each.memory}
            {...common}
            {...many}
          />
          <Chart
            title="Network out"
            kind="line"
            unit="bytes/s"
            series={each.network}
            {...common}
            {...many}
          />
        </>
      ) : (
        <>
          <Chart
            title="CPU"
            kind="area"
            unit="cores"
            series={sets.cpu}
            {...common}
          />
          <Chart
            title="Memory"
            kind="area"
            unit="bytes"
            series={sets.memory}
            {...common}
          />
          <Chart
            title="Network"
            kind="line"
            unit="bytes/s"
            series={sets.network}
            {...common}
          />
        </>
      )}
      <Chart
        title="Requests"
        kind="bars"
        unit="req/min"
        series={sets.requests}
        value={requestsIdle.value}
        legend={requestsIdle.legend}
        {...common}
      />
      <Chart
        title="Error rate"
        kind="area"
        unit="percent"
        series={sets.errors}
        {...common}
      />
      <Chart
        title="Response time"
        kind="line"
        unit="ms"
        series={sets.latency}
        head="p95"
        suffix=" p95"
        {...common}
      />
    </ChartGrid>
  );
};
