import { type IconName, iconOf } from "@/components/icon";
import { stateTone, type Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";
import { LABELS } from "@/lib/drift";
import { sentenceCase } from "@/lib/text";

// How a state looks wherever it shows: a tone, an icon and a word, so colour
// is never the only cue. StatusBadge and StatusDot (components/ui/status.tsx)
// draw one.
export type Look = { tone: Tone; icon: IconName; label: string };

// A deployment's status, as the API sends it, plus "superseded": an older
// deployment that still reads active after a newer one took over.
export type DeploymentState =
  | components["schemas"]["DeploymentStatus"]
  | "superseded";

const DEPLOYMENT: Record<DeploymentState, Look> = {
  queued: { tone: "mute", icon: "queued", label: "Queued" },
  building: { tone: "info", icon: "build", label: "Building" },
  deploying: { tone: "info", icon: "deploying", label: "Deploying" },
  active: { tone: "ok", icon: "check", label: "Active" },
  superseded: { tone: "mute", icon: "unknown", label: "Superseded" },
  failed: { tone: "bad", icon: "bad", label: "Failed" },
  cancelled: { tone: "mute", icon: "cancelled", label: "Cancelled" },
  removed: { tone: "mute", icon: "unknown", label: "Removed" }
};

// What a status the app doesn't know yet looks like: quiet, in its own word.
const unknownLook = (state: string): Look => {
  return { tone: "mute", icon: "unknown", label: sentenceCase(state) };
};

// deploymentLook is how a deployment status shows; one the app doesn't know
// yet shows as its own word.
export const deploymentLook = (status: DeploymentState): Look => {
  return DEPLOYMENT[status] ?? unknownLook(status);
};

// A deployment still on its way, and one that went wrong.
const BUSY: ReadonlySet<string> = new Set(["queued", "building", "deploying"]);

export const isBusy = (status: string | null | undefined): boolean => {
  return status != null && BUSY.has(status);
};

export const isFailed = (
  status: DeploymentState | null | undefined
): boolean => {
  return status === "failed";
};

// driftLook is how a placement's drift state shows (in sync, drifted,
// missing, stray, stale, unknown), or a deploy going out.
export const driftLook = (state: string): Look => {
  if (state === "deploying") return DEPLOYMENT.deploying;
  const label = LABELS[state];
  if (!label) return unknownLook(state);
  return { tone: stateTone[state] ?? "mute", icon: iconOf(state), label };
};

// The drift states that need someone to look: the board's attention list
// and the map's problem places.
export const ATTENTION: ReadonlySet<string> = new Set([
  "missing",
  "drifted",
  "stray",
  "stale"
]);
