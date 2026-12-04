import type { components } from "@/lib/api/schema";
import { duration as span } from "@/lib/time";

export type Deployment = components["schemas"]["Deployment"];

// What a deployment is now, as the service page shows it. Should an older
// deployment still read "active" after a newer one takes over, it is
// superseded: only the service's own active one is Active.
type Shown = Deployment["status"] | "superseded";

export const shownStatus = (d: Deployment, activeId: number | null): Shown => {
  return d.status === "active" && d.id !== activeId ? "superseded" : d.status;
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

// duration is a span as the deploy pages say it (lib/time duration), or a
// dash without one.
export const duration = (s: number | null): string => {
  return s == null ? "—" : span(s);
};

// tookSeconds is how long a deployment took from being asked for to being
// done (live, failed or cancelled); null while it runs.
export const tookSeconds = (d: Deployment): number | null => {
  return seconds(d.created_at, d.finished_at);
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
