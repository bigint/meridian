import { fleetNow } from "@/components/overview/figures";
import type { components } from "@/lib/api/schema";

export type Line = components["schemas"]["HistoryLine"];
type Series = components["schemas"]["HistorySeries"];
type Server = components["schemas"]["ServerSummary"];

// The newest value a line holds.
export const latest = (line: Line | undefined): number | null => {
  if (!line) return null;
  for (let i = line.points.length - 1; i >= 0; i--) {
    const v = line.points[i]?.[1];
    if (v != null) return v;
  }
  return null;
};

// The value a line holds at step t.
const valueAt = (line: Line | undefined, t: number): number | null => {
  return line?.points.find((p) => p[0] === t)?.[1] ?? null;
};

// The line of a metric: the one without a group, or one server's.
export const lineOf = (
  series: Series | undefined,
  metric: string,
  group?: number
): Line | undefined => {
  return series?.series.find(
    (l) =>
      l.metric === metric &&
      (group === undefined ? l.group === null : l.group === String(group))
  );
};

// A host's figures as its newest points say (or the points of step at).
// Cores and memory capacity are not kept on their own: a percent line and
// the line it is a share of give them (used / share).
export const hostNow = (
  series: Series | undefined,
  id?: number,
  at?: number
) => {
  const read = (metric: string) => {
    const line = lineOf(series, metric, id);
    return at === undefined ? latest(line) : valueAt(line, at);
  };
  const cpuPercent = read("cpu_percent");
  const coresUsed = read("cpu");
  const memory = read("memory");
  const memoryPercent = read("memory_percent");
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
    disk: read("disk_used") || null,
    load: read("load1"),
    cpuLine: lineOf(series, "cpu_percent", id)
  };
};

// The fleet's figures at its newest whole step. The newest step is often
// still waiting for some servers' rows, so its sums read low; fleetNow
// (components/overview/figures.ts) picks the step whose servers add up to
// the most.
export const fleetHost = (series: Series | undefined) => {
  return hostNow(series, undefined, fleetNow(series)?.at ?? undefined);
};

// The name a server goes by in a chart's legend.
export const shortNames = (servers: Server[]): Map<string, string> => {
  return new Map(servers.map((s) => [String(s.id), s.short_name]));
};
