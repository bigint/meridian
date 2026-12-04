import { useMemo } from "react";
import { Chart, type ChartSeries } from "@/components/charts/chart";
import { formatValue, type Range } from "@/components/charts/format";
import { ChartGrid } from "@/components/charts/stat-tile";
import {
  as,
  average,
  latest,
  lineOf,
  marks,
  peak,
  requestSeries,
  type Series,
  type Summary,
  type Tile,
  tileOf
} from "./metric-series";
import { averagePerMinute, WindowNote, windowOf } from "./window";

// The charts, each with the deploys of the range marked. The headlines
// over the whole range come from the summary, as the tiles' do.
export const MetricCharts = ({
  data,
  summary,
  range
}: {
  data: Series;
  summary: Summary | undefined;
  range: Range;
}) => {
  const deploys = useMemo(() => marks(data), [data]);
  const requests = useMemo(() => requestSeries(data), [data]);
  const latency = useMemo(
    () => [
      ...as(lineOf(data, "p50"), "p50", "2"),
      ...as(lineOf(data, "p95"), "p95", "1"),
      ...as(lineOf(data, "p99"), "p99", "3", true)
    ],
    [data]
  );
  const cpu = useMemo(() => as(lineOf(data, "cpu"), "CPU", "1"), [data]);
  const memory = useMemo(
    () => as(lineOf(data, "memory"), "Memory", "3"),
    [data]
  );
  const network = useMemo(
    () => [
      ...as(lineOf(data, "network_tx"), "Out", "1"),
      ...as(lineOf(data, "network_rx"), "In", "2")
    ],
    [data]
  );
  const errors = useMemo(
    () => as(lineOf(data, "error_rate"), "5xx", "4"),
    [data]
  );
  const points = (key: string) => lineOf(data, key)?.points;
  const tile = (key: Tile["key"]) => tileOf(summary, key);
  const window = windowOf(range, data);
  // The range's average, as the Requests tile says it.
  const perMin = summary
    ? averagePerMinute(tile("requests")?.value, windowOf(range, summary))
    : null;
  const common = { range, deploys, from: data.from, to: data.to };
  return (
    <div className="flex flex-col gap-2">
      <ChartGrid label="Charts">
        <Chart
          title="Requests"
          value={`${formatValue(perMin, "per_min")} avg`}
          sub={`Responses a minute, by status · avg over the ${window.label}`}
          kind="bars"
          unit="per_min"
          series={requests}
          {...common}
        />
        <Chart
          title="Response time"
          value={`${formatValue(tile("p95")?.value, "ms")} p95`}
          sub={`p50 ${formatValue(average(points("p50")), "ms")} · p99 ${formatValue(average(points("p99")), "ms")}, averaged over the steps`}
          kind="line"
          unit="ms"
          series={latency}
          {...common}
        />
        <Chart
          title="CPU"
          value={formatValue(latest(points("cpu")), "cores")}
          sub={`avg ${formatValue(average(points("cpu")), "cores")} · peak ${formatValue(peak(points("cpu")), "cores")}, replicas added up`}
          kind="area"
          unit="cores"
          series={cpu}
          {...common}
        />
        <Chart
          title="Memory"
          value={formatValue(latest(points("memory")), "bytes")}
          sub={`peak ${formatValue(peak(points("memory")), "bytes")}, replicas added up`}
          kind="area"
          unit="bytes"
          series={memory}
          {...common}
        />
        <Chart
          title="Network"
          value={`${formatValue(latest(points("network_tx")), "bytes_per_s")} out`}
          sub={`${formatValue(latest(points("network_rx")), "bytes_per_s")} in`}
          kind="line"
          unit="bytes_per_s"
          series={network}
          {...common}
        />
        <Chart
          title="Error rate"
          value={formatValue(tile("error_rate")?.value, "percent")}
          sub="5xx as a share of requests"
          kind="area"
          unit="percent"
          series={errors}
          {...common}
        />
      </ChartGrid>
      <WindowNote window={window} />
    </div>
  );
};

// The disk, from the service's own series.
export const DiskChart = ({ data, range }: { data: Series; range: Range }) => {
  const deploys = useMemo(() => marks(data), [data]);
  const disk = useMemo(
    () => [
      ...as(lineOf(data, "disk_write"), "Write", "1"),
      ...as(lineOf(data, "disk_read"), "Read", "2")
    ],
    [data]
  );
  const points = (key: string) => lineOf(data, key)?.points;
  return (
    <Chart
      title="Disk"
      value={`${formatValue(latest(points("disk_write")), "bytes_per_s")} written`}
      sub={`${formatValue(latest(points("disk_read")), "bytes_per_s")} read`}
      kind="line"
      unit="bytes_per_s"
      series={disk}
      range={range}
      deploys={deploys}
      from={data.from}
      to={data.to}
    />
  );
};

const TONES = ["1", "2", "3", "4"] as const;

// CPU, memory and network replica by replica: which one runs hot. The same
// four replicas (the busiest by CPU) are drawn in every chart, each in the
// same colour.
export const ReplicaCharts = ({
  data,
  range
}: {
  data: Series;
  range: Range;
}) => {
  const deploys = useMemo(() => marks(data), [data]);
  const groups = useMemo(() => {
    const order: string[] = [];
    for (const s of data.series) {
      if (s.group && s.group !== "other" && !order.includes(s.group)) {
        order.push(s.group);
      }
    }
    return order;
  }, [data]);
  const [cpu, memory, network] = useMemo(() => {
    const shown = groups.slice(0, 4);
    const pick = (metric: string): ChartSeries[] =>
      shown.flatMap((group, i) => {
        const s = data.series.find(
          (l) => l.metric === metric && l.group === group
        );
        return s
          ? [
              {
                key: s.key,
                label: s.label,
                tone: TONES[i] ?? "1",
                points: s.points
              }
            ]
          : [];
      });
    return [pick("cpu"), pick("memory"), pick("network_tx")];
  }, [data, groups]);
  const count = groups.length;
  const hasOther = data.series.some((s) => s.group === "other");
  // Every container seen in the range counts, a deploy's old ones too, so
  // this is containers, not the replicas running now.
  const value = `${count}${hasOther ? "+" : ""} ${count === 1 && !hasOther ? "container" : "containers"}`;
  const more =
    count > 4 || hasOther
      ? ` · the busiest 4 by CPU of ${count}${hasOther ? "+" : ""}`
      : "";
  const sub = `each container's average a step, in the ${range}${more}`;
  const common = { range, deploys, from: data.from, to: data.to };
  return (
    <>
      <Chart
        title="CPU by replica"
        value={value}
        sub={sub}
        kind="line"
        unit="cores"
        series={cpu}
        {...common}
      />
      <Chart
        title="Memory by replica"
        value={value}
        sub={sub}
        kind="line"
        unit="bytes"
        series={memory}
        {...common}
      />
      <Chart
        title="Network out by replica"
        value={value}
        sub={sub}
        kind="line"
        unit="bytes_per_s"
        series={network}
        {...common}
      />
    </>
  );
};
