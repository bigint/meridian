import {
  type Better,
  type Delta,
  deltaOf,
  type Unit
} from "@/components/charts/format";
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
export type HistoryLine = components["schemas"]["HistoryLine"];
type HistorySummary = components["schemas"]["HistorySummary"];
type Tile = components["schemas"]["HistoryTile"];

const UNITS = new Set([
  "cores",
  "percent",
  "bytes",
  "bytes/s",
  "req/min",
  "load",
  "ms",
  "count"
]);

// The API's unit names pass straight into the chart kit.
const unitOf = (unit: string): Unit => {
  return UNITS.has(unit) ? (unit as Unit) : "count";
};

// The units whose change reads in their own terms ("+12 ms", "+0.2 pt");
// the rest read as a share of the figure before ("+11%").
const ABSOLUTE: ReadonlySet<Unit> = new Set([
  "percent",
  "ms",
  "bytes",
  "cores"
]);

export const tileOf = (
  summary: HistorySummary | undefined,
  key: Tile["key"]
): Tile | undefined => {
  return summary?.tiles.find((t) => t.key === key);
};

// How far a tile's figure moved against the range before. better says
// which way is good: "up" (requests), "down" (errors, latency) or "none"
// (load).
export const change = (
  tile: Tile | undefined,
  better: Better
): Delta | undefined => {
  if (!tile) return undefined;
  const unit = unitOf(tile.unit);
  return deltaOf(tile.value, tile.previous, {
    unit,
    better,
    relative: !ABSOLUTE.has(unit)
  });
};

// A project's health in one badge, from its services' newest deployments.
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

// A project's health while its services are still being read: a spinner,
// or a warning when they couldn't be, never "No services" for either.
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

// A service's state for a dot and a word.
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

// How many services are active, on their way, and failed.
export const tally = (
  services: readonly Pick<ServiceSummary, "status">[]
): { active: number; busy: number; failed: number } => {
  return {
    active: services.filter((s) => s.status === "active").length,
    busy: services.filter((s) => isBusy(s.status)).length,
    failed: services.filter((s) => isFailed(s.status)).length
  };
};
