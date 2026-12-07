import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";
import {
  type DeploymentState,
  isBusy,
  isFailed,
  type Look
} from "@/lib/states";
import { pluralize } from "@/lib/text";

export type ServiceSummary = components["schemas"]["ServiceSummary"];

export const healthOf = (
  services: readonly Pick<ServiceSummary, "name" | "status">[]
): Look => {
  if (services.length === 0) {
    return { tone: "mute", icon: "empty", label: "No services" };
  }
  const failed = services.filter((s) => isFailed(s.status));
  if (failed.length > 0) {
    return { tone: "bad", icon: "bad", label: `${failed.length} failed` };
  }
  const busy = services.filter((s) => isBusy(s.status));
  if (busy.length > 0) {
    const name = busy.length === 1 ? busy[0]?.name : `${busy.length} services`;
    return { tone: "info", icon: "spinner", label: `${name} deploying` };
  }
  const active = services.filter((s) => s.status === "active").length;
  if (active === 0) {
    return { tone: "mute", icon: "unknown", label: "Not deployed yet" };
  }
  return {
    tone: "ok",
    icon: "check",
    label: `${pluralize(active, "service")} active`
  };
};

export const healthOfRead = (read: {
  data: { services: readonly ServiceSummary[] } | undefined;
  error: unknown;
}): Look => {
  if (read.data) return healthOf(read.data.services);
  if (read.error) {
    return { tone: "warn", icon: "warn", label: "Couldn't check" };
  }
  return { tone: "mute", icon: "spinner", label: "Checking" };
};

export const serviceLook = (
  status: DeploymentState | null
): {
  tone: Tone;
  word: string;
} => {
  if (status === "active") return { tone: "ok", word: "Active" };
  if (isFailed(status)) return { tone: "bad", word: "Failed" };
  if (isBusy(status)) return { tone: "info", word: "Deploying" };
  if (status === "cancelled") return { tone: "mute", word: "Cancelled" };
  return { tone: "mute", word: "No deploys" };
};

export const tally = (
  services: readonly Pick<ServiceSummary, "status">[]
): { active: number; busy: number; failed: number } => {
  return {
    active: services.filter((s) => s.status === "active").length,
    busy: services.filter((s) => isBusy(s.status)).length,
    failed: services.filter((s) => isFailed(s.status)).length
  };
};
