import { type IconName, iconOf } from "@/components/icon";
import { stateTone, type Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";
import { LABELS } from "@/lib/drift";
import { sentenceCase } from "@/lib/text";

export type Look = { tone: Tone; icon: IconName; label: string };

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

const unknownLook = (state: string): Look => {
  return { tone: "mute", icon: "unknown", label: sentenceCase(state) };
};

export const deploymentLook = (status: DeploymentState): Look => {
  return DEPLOYMENT[status] ?? unknownLook(status);
};

const BUSY: ReadonlySet<string> = new Set(["queued", "building", "deploying"]);

export const isBusy = (status: string | null | undefined): boolean => {
  return status != null && BUSY.has(status);
};

export const isFailed = (
  status: DeploymentState | null | undefined
): boolean => {
  return status === "failed";
};

export const driftLook = (state: string): Look => {
  if (state === "deploying") return DEPLOYMENT.deploying;
  const label = LABELS[state];
  if (!label) return unknownLook(state);
  return { tone: stateTone[state] ?? "mute", icon: iconOf(state), label };
};
