import type { components } from "@/lib/api/schema";
import { duration as span } from "@/lib/time";

export type Deployment = components["schemas"]["Deployment"];
type Service = components["schemas"]["ServiceDetail"];

// An older one still reading active after a newer took over is superseded.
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

export const seconds = (
  a: string | null | undefined,
  b: string | null | undefined
): number | null => {
  if (!a || !b) return null;
  const s = (Date.parse(b) - Date.parse(a)) / 1000;
  return Number.isFinite(s) && s >= 0 ? s : null;
};

export const duration = (s: number | null): string => {
  return s == null ? "—" : span(s);
};

// A replaced one's finish time says nothing of how long it took.
export const took = (
  d: Pick<Deployment, "status" | "created_at" | "finished_at">
): number | null => {
  return d.status === "removed" ? null : seconds(d.created_at, d.finished_at);
};

export const toLive = (
  d: Deployment,
  deployments: readonly Deployment[]
): number | null => {
  return seconds(d.created_at, liveAt(d, deployments));
};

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

// One overtaken before it ever ran is "cancelled" and doesn't count.
export const wentLive = (d: Pick<Deployment, "status">): boolean => {
  return d.status === "active" || d.status === "removed";
};

// A replaced one's finished_at is when it was itself replaced, so use the one before's.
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

export const canRollBack = (d: Deployment): boolean => {
  return wentLive(d) && d.image_available;
};

// Matches the server's retry; with changes staged only Deploy changes may deploy.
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
