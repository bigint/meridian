import {
  type HistorySeries,
  latest,
  lineOf
} from "@/components/charts/history";
import { median, took, wentLive } from "@/components/service/deployment";
import type { components } from "@/lib/api/schema";
import { duration } from "@/lib/time";
import { shortId } from "@/lib/uuid";

export type RecentDeployment = components["schemas"]["RecentDeployment"];

const WEEK = 7 * 24 * 3600 * 1000;

export const ms = (time: string | null | undefined): number | null =>
  time ? new Date(time).getTime() : null;

// span says how long a stretch of milliseconds is, short: "47 s",
// "2 m 31 s", "1 h 4 m".
export const span = (millis: number): string =>
  duration(Math.max(millis, 0) / 1000);

// ago says how long ago, short: "40 s ago", "18 min ago", "3 h ago",
// "yesterday", "4 days ago".
export const ago = (at: number, now: number): string => {
  const s = Math.max(Math.round((now - at) / 1000), 0);
  if (s < 60) return `${s} s ago`;
  if (s < 3600) return `${Math.floor(s / 60)} min ago`;
  if (s < 86400) return `${Math.floor(s / 3600)} h ago`;
  if (s < 2 * 86400) return "yesterday";
  return `${Math.floor(s / 86400)} days ago`;
};

// The deployment's tag, as the deploy markers write it: "api #42".
export const tag = (d: RecentDeployment) =>
  `${d.service.name} #${shortId(d.id)}`;

const finished = (d: RecentDeployment) => wentLive(d) || d.status === "failed";

// The week's deployments: how many finished, how many of those went live,
// which failed, the median from push to healthy (seconds), and how many
// started each day (oldest first).
export const week = (list: RecentDeployment[], now: number) => {
  const recent = list.filter((d) => (ms(d.created_at) ?? 0) > now - WEEK);
  const done = recent.filter(finished);
  const failed = done.filter((d) => d.status === "failed");
  const healthy = recent.filter((d) => d.status === "active").map(took);
  const perDay = Array.from({ length: 7 }, (_, i) => {
    const from = now - WEEK + i * (WEEK / 7);
    return recent.filter((d) => {
      const at = ms(d.created_at) ?? 0;
      return at >= from && at < from + WEEK / 7;
    }).length;
  });
  return {
    finished: done.length,
    succeeded: done.filter(wentLive).length,
    failed,
    median: median(healthy),
    perDay
  };
};

// The failed deployments that are still their service's newest: what the
// attention list shows, with the deployment still serving, if any.
export const stillFailed = (
  list: RecentDeployment[]
): { failed: RecentDeployment; serving?: RecentDeployment }[] => {
  const newest = new Map<string, RecentDeployment>();
  for (const d of list) {
    if (d.status === "cancelled") continue;
    const seen = newest.get(d.service_id);
    if (!seen || d.id > seen.id) newest.set(d.service_id, d);
  }
  return [...newest.values()]
    .filter((d) => d.status === "failed")
    .sort((a, b) => b.id.localeCompare(a.id))
    .map((failed) => ({
      failed,
      serving: list.find(
        (d) => d.service_id === failed.service_id && d.status === "active"
      )
    }));
};

// How many of the newest steps fleetNow looks back over: two minutes of the
// last hour's 30 s steps, as long as the server waits for a late server.
const LOOKBACK = 4;

export type FleetNow = {
  // The step the figures are from (seconds), when memory picked it.
  at: number | null;
  cpu: number | null;
  memory: { used: number; total: number } | null;
};

// The fleet's CPU and memory now, both from one step: the newest of the last
// few whose servers' memory adds up to the most. A step still waiting for
// some servers' rows holds only theirs, so its total (and its used memory
// and CPU) would read low; the servers' total memory says which steps are
// whole. Without memory, CPU is the newest step that has it.
export const fleetNow = (data: HistorySeries | undefined): FleetNow | null => {
  if (!data) return null;
  const used = lineOf(data, "memory")?.points ?? [];
  const share = lineOf(data, "memory_percent")?.points ?? [];
  const cpu = lineOf(data, "cpu_percent")?.points ?? [];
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
  if (steps.length === 0) return { at: null, cpu: latest(cpu), memory: null };
  const most = Math.max(...steps.map((s) => s.total));
  const whole = steps.find((s) => s.total >= most * 0.995) ?? steps[0];
  if (!whole) return null;
  return {
    at: whole.t,
    cpu: at(cpu, whole.t),
    memory: { used: whole.used, total: whole.total }
  };
};
