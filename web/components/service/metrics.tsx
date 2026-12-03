"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useMemo } from "react";
import {
  Chart,
  type ChartDeploy,
  type ChartSeries
} from "@/components/charts/chart";
import {
  type ChartTone,
  formatValue,
  type Range,
  type Unit
} from "@/components/charts/format";
import {
  HistoryOff,
  HistoryState,
  historyCode
} from "@/components/charts/history-state";
import {
  RANGE_NOTE,
  RangePicker,
  useRange
} from "@/components/charts/range-picker";
import { Key, StackBar } from "@/components/charts/stack-bar";
import {
  ChartGrid,
  type DeltaTone,
  StatGrid,
  StatTile
} from "@/components/charts/stat-tile";
import { Icon } from "@/components/icon";
import { Badge } from "@/components/page";
import { Facts } from "@/components/ui/facts";
import { EmptyRow, Table } from "@/components/ui/table";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import {
  averagePerMinute,
  avgNote,
  type Window,
  WindowNote,
  windowOf
} from "./window";

type Series = components["schemas"]["HistorySeries"];
type Line = components["schemas"]["HistoryLine"];
type Summary = components["schemas"]["HistorySummary"];
type Tile = components["schemas"]["HistoryTile"];
type TopRow = components["schemas"]["HistoryTopRow"];
type Point = components["schemas"]["HistoryPoint"];

// Every metric the charts draw, in one read.
const METRICS = [
  "requests",
  "errors_4xx",
  "errors_5xx",
  "error_rate",
  "p50",
  "p95",
  "p99",
  "cpu",
  "memory",
  "network_rx",
  "network_tx",
  "disk_read",
  "disk_write"
].join(",");

// The figures a series' points hold, gaps left out.
const values = (points: readonly Point[] | undefined): number[] => {
  const out: number[] = [];
  for (const p of points ?? []) {
    const v = p[1];
    if (typeof v === "number" && Number.isFinite(v)) out.push(v);
  }
  return out;
};

const latest = (points: readonly Point[] | undefined) => values(points).at(-1);
const average = (points: readonly Point[] | undefined) => {
  const v = values(points);
  return v.length ? v.reduce((a, b) => a + b, 0) / v.length : undefined;
};
const peak = (points: readonly Point[] | undefined) => {
  const v = values(points);
  return v.length ? Math.max(...v) : undefined;
};

const lineOf = (data: Series, key: string): Line | undefined =>
  data.series.find((s) => s.key === key);

const as = (
  line: Line | undefined,
  label: string,
  tone: ChartTone,
  dash = false
): ChartSeries[] =>
  line ? [{ key: line.key, label, tone, dash, points: line.points }] : [];

// A deploy marker, tagged with its number: "#42".
const marks = (data: Series): ChartDeploy[] =>
  data.deploys.map((d) => ({
    at: d.at,
    label: `#${d.deployment_id}`,
    deployment_id: d.deployment_id
  }));

// Requests a minute by class: what isn't a 4xx or a 5xx, the 4xx and the
// 5xx, stacked.
const requestSeries = (data: Series): ChartSeries[] => {
  const all = lineOf(data, "requests");
  const e4 = lineOf(data, "errors_4xx");
  const e5 = lineOf(data, "errors_5xx");
  if (!all) return [];
  const at = (line: Line | undefined) => {
    const m = new Map<number | null, number>();
    for (const p of line?.points ?? []) m.set(p[0] ?? null, p[1] ?? 0);
    return m;
  };
  const four = at(e4);
  const five = at(e5);
  const rest: Point[] = all.points.map((p) => {
    const t = p[0] ?? null;
    const v = p[1];
    return [
      t,
      v == null
        ? null
        : Math.max(0, v - (four.get(t) ?? 0) - (five.get(t) ?? 0))
    ];
  });
  return [
    { key: "ok", label: "2xx and 3xx", tone: "ok", points: rest },
    ...as(e4, "4xx", "warn"),
    ...as(e5, "5xx", "bad")
  ];
};

const tileOf = (summary: Summary, key: Tile["key"]) =>
  summary.tiles.find((t) => t.key === key);

// A tile's change from the range before: in points for a percentage, in
// percent for totals, else in its own unit.
const delta = (
  value: number | null | undefined,
  previous: number | null | undefined,
  unit: Unit,
  lowerIsBetter: boolean | null,
  relative = false
): { text: string; tone: DeltaTone } | undefined => {
  if (value == null || previous == null) return undefined;
  const diff = value - previous;
  const sign = diff > 0 ? "+" : "−";
  const tone: DeltaTone =
    lowerIsBetter == null || diff === 0
      ? "flat"
      : diff < 0 === lowerIsBetter
        ? "good"
        : "bad";
  if (relative) {
    if (previous === 0) return undefined;
    const pct = Math.round((Math.abs(diff) / previous) * 100);
    return pct === 0
      ? { text: "flat", tone: "flat" }
      : { text: `${sign}${pct}%`, tone };
  }
  if (unit === "percent") {
    const pt = Math.abs(diff);
    return pt < 0.005
      ? { text: "flat", tone: "flat" }
      : { text: `${sign}${pt.toFixed(2)} pt`, tone };
  }
  const shown = formatValue(Math.abs(diff), unit);
  return shown === formatValue(0, unit)
    ? { text: "flat", tone: "flat" }
    : { text: `${sign}${shown}`, tone };
};

// The six tiles over the range, each against the range before.
const Tiles = ({ summary, window }: { summary: Summary; window: Window }) => {
  const requests = tileOf(summary, "requests");
  const errors = tileOf(summary, "error_rate");
  const p95 = tileOf(summary, "p95");
  const cpu = tileOf(summary, "cpu");
  const memory = tileOf(summary, "memory");
  const egress = tileOf(summary, "egress");
  const fivexx =
    requests?.value != null && errors?.value != null
      ? (requests.value * errors.value) / 100
      : null;
  // "the 24h before"; shortened, "the 14 days before".
  const prior = window.shortened
    ? window.label.replace(/^last /, "")
    : window.label;
  const before = (tile: Tile | undefined, unit: Unit) =>
    `${formatValue(tile?.previous, unit)} the ${prior} before`;
  // CPU and memory are means over the range; the charts below read now.
  const average = (tile: Tile | undefined, unit: Unit) =>
    `avg over the ${window.label} · ${before(tile, unit)}`;
  return (
    <div className="flex flex-col gap-2">
      <StatGrid label="Summary">
        <StatTile
          label="Requests"
          value={formatValue(
            averagePerMinute(requests?.value, window),
            "per_min"
          )}
          delta={delta(
            requests?.value,
            requests?.previous,
            "count",
            null,
            true
          )}
          spark={requests?.spark}
          note={avgNote(requests?.value, window)}
        />
        <StatTile
          label="Error rate"
          value={formatValue(errors?.value, "percent")}
          delta={delta(errors?.value, errors?.previous, "percent", true)}
          spark={errors?.spark}
          tone="bad"
          note={
            fivexx != null
              ? `${formatValue(Math.round(fivexx), "count")} 5xx responses`
              : undefined
          }
        />
        <StatTile
          label="p95 latency"
          value={formatValue(p95?.value, "ms")}
          delta={delta(p95?.value, p95?.previous, "ms", true)}
          spark={p95?.spark}
          tone="2"
          note={before(p95, "ms")}
        />
        <StatTile
          label="CPU"
          value={formatValue(cpu?.value, "cores")}
          delta={delta(cpu?.value, cpu?.previous, "cores", null)}
          spark={cpu?.spark}
          note={average(cpu, "cores")}
        />
        <StatTile
          label="Memory"
          value={formatValue(memory?.value, "bytes")}
          delta={delta(memory?.value, memory?.previous, "bytes", null)}
          spark={memory?.spark}
          tone="3"
          note={average(memory, "bytes")}
        />
        <StatTile
          label="Egress"
          value={formatValue(egress?.value, "bytes")}
          delta={delta(egress?.value, egress?.previous, "bytes", null, true)}
          spark={egress?.spark}
          tone="2"
          note="sent to clients"
        />
      </StatGrid>
      <WindowNote window={window} />
    </div>
  );
};

// The charts, each with the deploys of the range marked. The headlines
// over the whole range come from the summary, as the tiles' do.
const Charts = ({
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
  const tile = (key: Tile["key"]) =>
    summary ? tileOf(summary, key) : undefined;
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
const Disk = ({ data, range }: { data: Series; range: Range }) => {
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
const Replicas = ({ data, range }: { data: Series; range: Range }) => {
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
        series={pick("cpu")}
        {...common}
      />
      <Chart
        title="Memory by replica"
        value={value}
        sub={sub}
        kind="line"
        unit="bytes"
        series={pick("memory")}
        {...common}
      />
      <Chart
        title="Network out by replica"
        value={value}
        sub={sub}
        kind="line"
        unit="bytes_per_s"
        series={pick("network_tx")}
        {...common}
      />
    </>
  );
};

// A card beside the charts: a title line, its content, and a faint note
// when the answer covers less than the range.
const Panel = ({
  title,
  meta,
  window,
  children
}: {
  title: string;
  meta?: React.ReactNode;
  window?: Window;
  children: React.ReactNode;
}) => {
  return (
    <section
      className="flex min-w-0 flex-col rounded-tile border border-line bg-canvas"
      aria-label={title}
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3 font-medium">
        <span>{title}</span>
        {meta && (
          <span className="text-xs font-normal text-ink-muted">{meta}</span>
        )}
      </div>
      {children}
      {window && (
        <WindowNote
          window={window}
          className="border-t border-line px-4 py-2.5"
        />
      )}
    </section>
  );
};

const errorShare = (r: TopRow) =>
  r.requests > 0 ? (r.errors / r.requests) * 100 : 0;

const Paths = ({ rows }: { rows: TopRow[] }) => {
  return (
    <div className="relative overflow-x-auto">
      <Table className="w-full">
        <thead>
          <tr>
            <th scope="col">Path</th>
            <th scope="col" className="text-end">
              Requests
            </th>
            <th scope="col" className="text-end">
              p95
            </th>
            <th scope="col" className="text-end">
              Errors
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((r) => {
            const share = errorShare(r);
            return (
              <tr key={r.key}>
                <td className="font-mono text-xs text-ink">{r.key || "/"}</td>
                <td className="text-end">{formatValue(r.requests, "count")}</td>
                <td className="text-end">{formatValue(r.p95, "ms")}</td>
                <td className="text-end">
                  {share >= 1 ? (
                    <Badge tone="bad">{formatValue(share, "percent")}</Badge>
                  ) : (
                    formatValue(share, "percent")
                  )}
                </td>
              </tr>
            );
          })}
          {rows.length === 0 && (
            <EmptyRow columns={4}>No requests in this range.</EmptyRow>
          )}
        </tbody>
      </Table>
    </div>
  );
};

const CLASSES: {
  label: string;
  tone: ChartTone;
  test: (s: number) => boolean;
}[] = [
  { label: "2xx", tone: "ok", test: (s) => s < 300 },
  { label: "3xx", tone: "1", test: (s) => s >= 300 && s < 400 },
  { label: "4xx", tone: "warn", test: (s) => s >= 400 && s < 500 },
  { label: "5xx", tone: "bad", test: (s) => s >= 500 }
];

const StatusCodes = ({
  rows,
  paths
}: {
  rows: TopRow[];
  paths: TopRow[] | undefined;
}) => {
  const total = rows.reduce((sum, r) => sum + r.requests, 0);
  const parts = CLASSES.map((c) => ({
    label: c.label,
    tone: c.tone,
    value: rows
      .filter((r) => c.test(Number(r.key)))
      .reduce((sum, r) => sum + r.requests, 0)
  }));
  const fivexx = parts[3]?.value ?? 0;
  // The path that answered most of the 5xx, when one did.
  const worst = [...(paths ?? [])].sort((a, b) => b.errors - a.errors)[0];
  const mostly =
    worst && fivexx > 0 && worst.errors * 2 > fivexx ? worst.key || "/" : null;
  if (total === 0) {
    return (
      <p className="p-4 text-xs text-ink-muted">No requests in this range.</p>
    );
  }
  return (
    <>
      <div className="flex flex-col gap-4 p-4">
        <StackBar parts={parts} />
        <Facts>
          {parts.map((p) => (
            <div key={p.label} className="contents">
              <dt className="inline-flex items-center gap-1.5">
                <Key tone={p.tone} /> {p.label}
              </dt>
              <dd>
                {formatValue(p.value, "count")} ·{" "}
                {formatValue((p.value / total) * 100, "percent")}
                {p.label === "5xx" && mostly && (
                  <>
                    {" "}
                    · mostly <span className="font-mono">{mostly}</span>
                  </>
                )}
              </dd>
            </div>
          ))}
        </Facts>
      </div>
      <div className="mt-auto border-t border-line px-4 py-2.5 text-xs text-ink-muted">
        Counted by Torii from every request it proxied.
      </div>
    </>
  );
};

// The Metrics tab: the service's traffic, latency and resources over a
// range, with its deploys marked, from history. With history off it says
// so, and the live views elsewhere keep working.
export const ServiceMetrics = ({ serviceId }: { serviceId: number }) => {
  const [range, setRange] = useRange("24h");
  const scope = { scope: "service" as const, id: serviceId, range };
  const summary = useQuery(queries.historySummary(scope));
  const series = useQuery(
    queries.historySeries({ ...scope, metrics: METRICS })
  );
  const replicas = useQuery(
    queries.historySeries({
      ...scope,
      metrics: "cpu,memory,network_tx",
      by: "replica"
    })
  );
  const paths = useQuery(
    queries.historyTop({ ...scope, by: "path", limit: 5 })
  );
  const statuses = useQuery(
    queries.historyTop({ ...scope, by: "status", limit: 50 })
  );
  const pathsWindow = windowOf(range, paths.data);
  const statusWindow = windowOf(range, statuses.data);

  if (historyCode(summary.error) === "off") {
    return (
      <section
        className="flex flex-col items-center gap-2 rounded-tile border border-line bg-canvas px-4 py-10 text-center"
        aria-label="History"
      >
        <Icon name="disk" size={24} className="text-ink-muted" />
        <HistoryOff />
        <p className="text-xs text-ink-muted">
          Live stats and{" "}
          <Link
            href={`/services/${serviceId}/logs`}
            className="text-accent hover:underline"
          >
            live logs
          </Link>{" "}
          work without it.
        </p>
      </section>
    );
  }

  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
          <span className="size-2 rounded-full bg-accent" aria-hidden="true" />
          Deploys marked on every chart
        </span>
      </div>
      <HistoryState query={summary}>
        {(data) => <Tiles summary={data} window={windowOf(range, data)} />}
      </HistoryState>
      <HistoryState query={series}>
        {(data) => <Charts data={data} summary={summary.data} range={range} />}
      </HistoryState>
      <div className="flex flex-col gap-2">
        <ChartGrid label="Disk and replicas">
          <HistoryState query={series}>
            {(data) => <Disk data={data} range={range} />}
          </HistoryState>
          <HistoryState query={replicas}>
            {(data) => <Replicas data={data} range={range} />}
          </HistoryState>
        </ChartGrid>
        {replicas.data && (
          <WindowNote window={windowOf(range, replicas.data)} />
        )}
      </div>
      <ChartGrid label="Requests">
        <Panel
          title="Busiest paths"
          meta={`by requests · ${pathsWindow.label}`}
          window={pathsWindow}
        >
          <HistoryState query={paths}>
            {(data) => <Paths rows={data.rows} />}
          </HistoryState>
        </Panel>
        <Panel
          title="Status codes"
          meta={
            statuses.data
              ? `${formatValue(
                  statuses.data.rows.reduce((sum, r) => sum + r.requests, 0),
                  "count"
                )} requests · ${statusWindow.label}`
              : undefined
          }
          window={statusWindow}
        >
          <HistoryState query={statuses}>
            {(data) => (
              <StatusCodes rows={data.rows} paths={paths.data?.rows} />
            )}
          </HistoryState>
        </Panel>
      </ChartGrid>
    </>
  );
};
