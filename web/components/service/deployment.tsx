import type { components } from "@/lib/api/schema";
import { duration as span } from "@/lib/time";

export type Deployment = components["schemas"]["Deployment"];
type Service = components["schemas"]["ServiceDetail"];

// What a deployment is now, as the service page shows it. Should an older
// deployment still read "active" after a newer one takes over, it is
// superseded: only the service's own active one is Active.
type Shown = Deployment["status"] | "superseded";

export const shownStatus = (d: Deployment, activeId: string | null): Shown => {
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

// took is how long a deployment took from being asked for to being done
// (live, failed or cancelled), in seconds; null while it runs. A replaced
// one ("removed") finished when a newer one replaced it, which says nothing
// of how long it took, so its time isn't known.
export const took = (
  d: Pick<Deployment, "status" | "created_at" | "finished_at">
): number | null => {
  return d.status === "removed" ? null : seconds(d.created_at, d.finished_at);
};

// toLive is how long a deployment took from being asked for to going live,
// in seconds; null for one that didn't, or when that isn't known (see
// liveAt).
export const toLive = (
  d: Deployment,
  deployments: readonly Deployment[]
): number | null => {
  return seconds(d.created_at, liveAt(d, deployments));
};

// median is the middle of the known values (with an even count, the mean
// of the two in the middle); null without any.
export const median = (values: readonly (number | null)[]): number | null => {
  const sorted = values
    .filter((v): v is number => v != null)
    .sort((a, b) => a - b);
  if (sorted.length === 0) return null;
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2
    ? (sorted[mid] ?? null)
    : ((sorted[mid - 1] ?? 0) + (sorted[mid] ?? 0)) / 2;
};

// wentLive says whether a deployment went live: it is active, or it was
// active and a newer one replaced it ("removed"). This is what every page
// counts as a deploy that succeeded. One that a newer one overtook before it
// ever ran is "cancelled", and doesn't count.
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

// canRollBack says whether a rollback to a deployment makes sense: it went
// live, and its image is still kept. A failed one is known not to run, and
// one whose image was cleaned up has nothing to start.
export const canRollBack = (d: Deployment): boolean => {
  return wentLive(d) && d.image_available;
};

// canRetry says whether a deployment's build can be tried again, as the
// server's retry does: it failed or was cancelled, it has a commit of the
// repository and branch the service builds from now, and nothing newer is on
// its way or live: retrying it then would replace newer code, or undo a
// rollback (a rollback goes back). With changes staged, the service page's
// Deploy changes is the one way to deploy: a retry would ship the saved
// variables but not the staged settings.
export const canRetry = (
  d: Deployment,
  service: Pick<Service, "settings" | "pending_changes" | "active">,
  deployments: readonly Deployment[]
): boolean => {
  const { source } = service.settings;
  const activeId = service.active?.id ?? null;
  const newer = deployments.some(
    (x) =>
      x.id > d.id &&
      (x.status === "queued" ||
        x.status === "building" ||
        x.status === "deploying" ||
        x.status === "active")
  );
  return (
    source.kind === "repo" &&
    d.repo === (source.repo ?? null) &&
    d.branch === (source.branch ?? null) &&
    service.pending_changes === 0 &&
    (d.status === "failed" || d.status === "cancelled") &&
    d.commit_sha !== null &&
    (activeId == null || d.id > activeId) &&
    !newer
  );
};

// The deployment a rollback from the active one would start: the newest
// older one that went live, with its image still kept.
export const rollbackTarget = (
  deployments: readonly Deployment[],
  activeId: string | null
): Deployment | null => {
  if (activeId == null) return null;
  let best: Deployment | null = null;
  for (const d of deployments) {
    if (d.id < activeId && canRollBack(d)) {
      if (!best || d.id > best.id) best = d;
    }
  }
  return best;
};
