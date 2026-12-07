import {
  type HistoryLine,
  type HistorySeries,
  latest,
  lineOf
} from "@/components/charts/history";
import { fleetNow } from "@/components/overview/figures";
import type { components } from "@/lib/api/schema";

type Server = components["schemas"]["ServerSummary"];

const valueAt = (line: HistoryLine | undefined, t: number): number | null => {
  return line?.points.find((p) => p[0] === t)?.[1] ?? null;
};

// Cores and memory capacity come from a percent line and its base (used / share).
export const hostNow = (
  series: HistorySeries | undefined,
  id?: string,
  at?: number
) => {
  const key = (metric: string) =>
    id === undefined ? metric : `${metric}:${id}`;
  const read = (metric: string) => {
    const line = lineOf(series, key(metric));
    return at === undefined ? latest(line?.points) : valueAt(line, at);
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
    // The agent stores 0 when it can't read the disk, so 0 means unknown.
    disk: read("disk_used") || null,
    load: read("load1"),
    cpuLine: lineOf(series, key("cpu_percent"))
  };
};

// The newest step often lacks some servers' rows; fleetNow picks a whole one.
export const fleetHost = (series: HistorySeries | undefined) => {
  return hostNow(series, undefined, fleetNow(series)?.at ?? undefined);
};

export const shortNames = (servers: Server[]): Map<string, string> => {
  return new Map(servers.map((s) => [String(s.id), s.short_name]));
};
