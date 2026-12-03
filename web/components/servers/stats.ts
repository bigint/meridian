import { formatValue, type Unit } from "@/components/charts/format";
import type { components } from "@/lib/api/schema";

export type Line = components["schemas"]["HistoryLine"];
export type Series = components["schemas"]["HistorySeries"];
export type Tile = components["schemas"]["HistoryTile"];
type Server = components["schemas"]["ServerSummary"];

// The newest value a line holds.
export function latest(line: Line | undefined): number | null {
  if (!line) return null;
  for (let i = line.points.length - 1; i >= 0; i--) {
    const v = line.points[i]?.[1];
    if (v != null) return v;
  }
  return null;
}

// The line of a metric: the one without a group, or one server's.
export function lineOf(
  series: Series | undefined,
  metric: string,
  group?: number
): Line | undefined {
  return series?.series.find(
    (l) =>
      l.metric === metric &&
      (group === undefined ? l.group === null : l.group === String(group))
  );
}

// A host's figures as its newest points say. Cores and memory capacity are
// not kept on their own: a percent line and the line it is a share of give
// them (used / share).
export type Host = {
  cpuPercent: number | null;
  cores: number | null;
  coresUsed: number | null;
  memory: number | null;
  memoryTotal: number | null;
  memoryPercent: number | null;
  disk: number | null;
  load: number | null;
  cpuLine: Line | undefined;
};

export function hostNow(series: Series | undefined, id?: number): Host {
  const at = (metric: string) => latest(lineOf(series, metric, id));
  const cpuPercent = at("cpu_percent");
  const coresUsed = at("cpu");
  const memory = at("memory");
  const memoryPercent = at("memory_percent");
  return {
    cpuPercent,
    coresUsed,
    cores:
      coresUsed != null && cpuPercent != null && cpuPercent > 0
        ? Math.round((coresUsed * 100) / cpuPercent)
        : null,
    memory,
    memoryPercent,
    memoryTotal:
      memory != null && memoryPercent ? (memory * 100) / memoryPercent : null,
    // The agent stores 0 when it can't read the disk, and a disk never holds
    // 0 bytes, so 0 means unknown.
    disk: at("disk_used") || null,
    load: at("load1"),
    cpuLine: lineOf(series, "cpu_percent", id)
  };
}

// The change from the previous range as a signed figure.
export function change(
  value: number | null,
  previous: number | null,
  unit: Unit
): { text: string; tone: "flat" } | undefined {
  if (value == null || previous == null) return undefined;
  const diff = value - previous;
  const sign = diff < 0 ? "−" : "+";
  return { text: `${sign}${formatValue(Math.abs(diff), unit)}`, tone: "flat" };
}

// The name a server goes by in a chart's legend.
export function shortNames(servers: Server[]): Map<string, string> {
  return new Map(servers.map((s) => [String(s.id), s.short_name]));
}
