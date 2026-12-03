import type { components } from "@/lib/api/schema";

export type RecentDeployment = components["schemas"]["RecentDeployment"];
export type HistorySeries = components["schemas"]["HistorySeries"];
export type HistoryLine = components["schemas"]["HistoryLine"];
export type HistorySummary = components["schemas"]["HistorySummary"];
export type HistoryTile = components["schemas"]["HistoryTile"];

const WEEK = 7 * 24 * 3600 * 1000;

export const ms = (time: string | null | undefined): number | null =>
  time ? new Date(time).getTime() : null;

// span says how long, short: "47 s", "2 m 31 s", "1 h 4 m".
export function span(millis: number): string {
  const s = Math.max(Math.round(millis / 1000), 0);
  if (s < 60) return `${s} s`;
  if (s < 3600) {
    const rest = s % 60;
    return rest ? `${Math.floor(s / 60)} m ${rest} s` : `${s / 60} m`;
  }
  const m = Math.floor(s / 60);
  return m % 60 ? `${Math.floor(m / 60)} h ${m % 60} m` : `${m / 60} h`;
}

// ago says how long ago, short: "40 s ago", "18 min ago", "3 h ago",
// "yesterday", "4 days ago".
export function ago(at: number, now: number): string {
  const s = Math.max(Math.round((now - at) / 1000), 0);
  if (s < 60) return `${s} s ago`;
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 2 * 86400) return "yesterday";
  return `${Math.floor(s / 86400)} days ago`;
}

// silentFor is how long, roughly: "3 h", "40 min", "2 days".
export function silentFor(at: number, now: number): string {
  const s = Math.max(Math.round((now - at) / 1000), 0);
  if (s < 3600) return `${Math.max(Math.floor(s / 60), 1)} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  const d = Math.floor(s / 86400);
  return d === 1 ? "1 day" : `${d} days`;
}

// clock is a time of day in UTC, as the rest of the app shows times: "14:30".
export function clock(at: number): string {
  const t = new Date(at);
  return `${String(t.getUTCHours()).padStart(2, "0")}:${String(t.getUTCMinutes()).padStart(2, "0")}`;
}

// The deployment's tag, as the deploy markers write it: "api #42".
export const tag = (d: RecentDeployment) => `${d.service.name} #${d.id}`;

// How long a finished deployment took from push to its end, when that is
// known. A superseded one ("removed") ended when the next one went out, so
// its own length isn't.
export function took(d: RecentDeployment): number | null {
  const start = ms(d.created_at);
  const end = ms(d.finished_at);
  if (start == null || end == null || d.status === "removed") return null;
  return end - start;
}

export function median(values: number[]): number | null {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2
    ? (sorted[mid] ?? null)
    : ((sorted[mid - 1] ?? 0) + (sorted[mid] ?? 0)) / 2;
}

const succeeded = (d: RecentDeployment) =>
  d.status === "active" || d.status === "removed";
const finished = (d: RecentDeployment) => succeeded(d) || d.status === "failed";

// The week's deployments: how many finished, how many of those went live,
// which failed, the median from push to healthy, and how many started each
// day (oldest first).
export function week(list: RecentDeployment[], now: number) {
  const recent = list.filter((d) => (ms(d.created_at) ?? 0) > now - WEEK);
  const done = recent.filter(finished);
  const failed = done.filter((d) => d.status === "failed");
  const healthy = recent
    .filter((d) => d.status === "active")
    .map(took)
    .filter((t): t is number => t != null);
  const perDay = Array.from({ length: 7 }, (_, i) => {
    const from = now - WEEK + i * (WEEK / 7);
    return recent.filter((d) => {
      const at = ms(d.created_at) ?? 0;
      return at >= from && at < from + WEEK / 7;
    }).length;
  });
  return {
    finished: done.length,
    succeeded: done.filter(succeeded).length,
    failed,
    median: median(healthy),
    perDay
  };
}

// The failed deployments that are still their service's newest: what the
// attention list shows, with the deployment still serving, if any.
export function stillFailed(
  list: RecentDeployment[]
): { failed: RecentDeployment; serving?: RecentDeployment }[] {
  const newest = new Map<number, RecentDeployment>();
  for (const d of list) {
    if (d.status === "cancelled") continue;
    const seen = newest.get(d.service_id);
    if (!seen || d.id > seen.id) newest.set(d.service_id, d);
  }
  return [...newest.values()]
    .filter((d) => d.status === "failed")
    .sort((a, b) => b.id - a.id)
    .map((failed) => ({
      failed,
      serving: list.find(
        (d) => d.service_id === failed.service_id && d.status === "active"
      )
    }));
}

// The history answer's line for a metric (and group), if it has one.
export function line(
  data: HistorySeries | undefined,
  key: string
): HistoryLine | undefined {
  return data?.series.find((s) => s.key === key);
}

// The values of a line that were kept, oldest first.
export function values(l: HistoryLine | undefined): number[] {
  if (!l) return [];
  return l.points
    .map((p) => p[1])
    .filter((v): v is number => typeof v === "number" && Number.isFinite(v));
}

export const mean = (vs: number[]) =>
  vs.length ? vs.reduce((a, b) => a + b, 0) / vs.length : null;

export const last = (vs: number[]) => vs[vs.length - 1] ?? null;

// How many of the newest steps fleetNow looks back over: two minutes of the
// last hour's 30 s steps, as long as the server waits for a late server.
const LOOKBACK = 4;

export type FleetNow = {
  cpu: number | null;
  memory: { used: number; total: number } | null;
};

// The fleet's CPU and memory now, both from one step: the newest of the last
// few whose servers' memory adds up to the most. A step still waiting for
// some servers' rows holds only theirs, so its total (and its used memory
// and CPU) would read low; the servers' total memory says which steps are
// whole. Without memory, CPU is the newest step that has it.
export function fleetNow(data: HistorySeries | undefined): FleetNow | null {
  if (!data) return null;
  const used = line(data, "memory")?.points ?? [];
  const share = line(data, "memory_percent")?.points ?? [];
  const cpu = line(data, "cpu_percent")?.points ?? [];
  const at = (points: typeof cpu, t: number | null | undefined) => {
    const v = points.find((p) => p[0] === t)?.[1];
    return typeof v === "number" && Number.isFinite(v) ? v : null;
  };
  const steps: { t: number; used: number; total: number }[] = [];
  for (let i = used.length - 1; i >= 0 && steps.length < LOOKBACK; i--) {
    const t = used[i]?.[0];
    const u = used[i]?.[1];
    const p = at(share, t);
    if (typeof t === "number" && typeof u === "number" && p != null && p > 0) {
      steps.push({ t, used: u, total: (u * 100) / p });
    }
  }
  if (steps.length === 0) {
    const kept = cpu
      .map((p) => p[1])
      .filter((v): v is number => typeof v === "number" && Number.isFinite(v));
    return { cpu: last(kept), memory: null };
  }
  const most = Math.max(...steps.map((s) => s.total));
  const whole = steps.find((s) => s.total >= most * 0.995) ?? steps[0];
  if (!whole) return null;
  return {
    cpu: at(cpu, whole.t),
    memory: { used: whole.used, total: whole.total }
  };
}

// The fleet's memory now: what is used and the servers' total, from the
// newest whole step (fleetNow).
export function memoryNow(
  data: HistorySeries | undefined
): { used: number; total: number } | null {
  return fleetNow(data)?.memory ?? null;
}

export const tile = (summary: HistorySummary | undefined, key: string) =>
  summary?.tiles.find((t) => t.key === key);
