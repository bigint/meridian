import { Badge } from "@/components/page";
import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";

export type Deployment = components["schemas"]["Deployment"];

// What a deployment is now, as the service page shows it. Should an older
// deployment still read "active" after a newer one takes over, it is
// superseded: only the service's own active one is Active.
type Shown = Deployment["status"] | "superseded";

export const shownStatus = (d: Deployment, activeId: number | null): Shown => {
  return d.status === "active" && d.id !== activeId ? "superseded" : d.status;
};

// Each status is a symbol and a word as well as a tint, so colour is never
// the only cue.
const looks: Record<Shown, { tone: Tone; text: string }> = {
  queued: { tone: "info", text: "… Queued" },
  building: { tone: "info", text: "↻ Building" },
  deploying: { tone: "info", text: "↑ Deploying" },
  active: { tone: "ok", text: "✓ Active" },
  superseded: { tone: "mute", text: "– Superseded" },
  failed: { tone: "bad", text: "✕ Failed" },
  cancelled: { tone: "mute", text: "⊘ Cancelled" },
  removed: { tone: "mute", text: "Removed" }
};

export const StatusBadge = ({ status }: { status: Shown | null }) => {
  if (!status) return <Badge>No deploys yet</Badge>;
  const look = looks[status];
  return <Badge tone={look.tone}>{look.text}</Badge>;
};

export const kindWords: Record<Deployment["kind"], string> = {
  push: "push",
  manual: "deploy",
  rollback: "rollback",
  redeploy: "redeploy"
};

// seconds is how long from a to b, or null without both.
export const seconds = (
  a: string | null | undefined,
  b: string | null | undefined
): number | null => {
  if (!a || !b) return null;
  const s = (Date.parse(b) - Date.parse(a)) / 1000;
  return Number.isFinite(s) && s >= 0 ? s : null;
};

// duration is a span as the deploy pages say it: "41 s", "2 m 31 s",
// "1 h 4 m".
export const duration = (s: number | null): string => {
  if (s == null) return "—";
  const whole = Math.round(s);
  if (whole < 60) return `${whole} s`;
  const m = Math.floor(whole / 60);
  if (m < 60) return `${m} m ${String(whole % 60).padStart(2, "0")} s`;
  return `${Math.floor(m / 60)} h ${m % 60} m`;
};

// tookSeconds is how long a deployment took from being asked for to being
// done (live, failed or cancelled); null while it runs.
export const tookSeconds = (d: Deployment): number | null => {
  return seconds(d.created_at, d.finished_at);
};

// clock is a time of day in UTC, "14:12", for "made 18 min ago, 14:12".
export const clock = (time: string): string => {
  const d = new Date(time);
  const two = (n: number) => String(n).padStart(2, "0");
  return `${two(d.getUTCHours())}:${two(d.getUTCMinutes())}`;
};

// wentLive says whether a deployment went live: it is active, or it was
// active and a newer one replaced it ("removed"). This is what every page
// counts as a deploy that succeeded. The API keeps no separate mark, so a
// rare deploy that a newer one overtook before it ever ran is also
// "removed", and counts too.
export const wentLive = (d: Pick<Deployment, "status">): boolean => {
  return d.status === "active" || d.status === "removed";
};

// liveAt is when a deployment that went live did: an active one's
// finished_at, and for a replaced one the moment the one before it was
// replaced (its finished_at is when it was itself replaced). null for one
// that didn't go live, or when the one before isn't in the list.
export const liveAt = (
  d: Deployment,
  deployments: readonly Deployment[]
): string | null => {
  if (d.status === "active") return d.finished_at;
  if (d.status !== "removed") return null;
  let before: Deployment | undefined;
  for (const o of deployments) {
    if (
      o.service_id === d.service_id &&
      o.id < d.id &&
      wentLive(o) &&
      (!before || o.id > before.id)
    ) {
      before = o;
    }
  }
  const at = before?.status === "removed" ? before.finished_at : null;
  return at && Date.parse(at) >= Date.parse(d.created_at) ? at : null;
};

// The deployment a rollback from the active one would start: the newest
// older one with an image that went live.
export const rollbackTarget = (
  deployments: readonly Deployment[],
  activeId: number | null
): Deployment | null => {
  if (activeId == null) return null;
  let best: Deployment | null = null;
  for (const d of deployments) {
    if (d.id < activeId && d.image !== "" && wentLive(d)) {
      if (!best || d.id > best.id) best = d;
    }
  }
  return best;
};
