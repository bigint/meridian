import type { IconName } from "@/components/icon";
import { stateTone, type Tone } from "@/components/ui/tone";
import type { DeploymentStatus, DriftState } from "@/lib/api/types";
import { LABELS } from "@/lib/drift";

export interface Look {
  tone: Tone;
  icon: IconName;
  label: string;
}

export type DeploymentState = DeploymentStatus | "superseded";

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

export const deploymentLook = (status: DeploymentState): Look => {
  return DEPLOYMENT[status];
};

export const isBusy = (
  status: DeploymentState | null | undefined
): status is "queued" | "building" | "deploying" => {
  return status === "queued" || status === "building" || status === "deploying";
};

export const isFailed = (
  status: DeploymentState | null | undefined
): boolean => {
  return status === "failed";
};

export const driftLook = (state: DriftState): Look => {
  return { tone: stateTone[state], icon: state, label: LABELS[state] };
};
