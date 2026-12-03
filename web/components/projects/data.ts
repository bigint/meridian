import type { Unit } from "@/components/charts/format";
import { formatValue } from "@/components/charts/format";
import type { DeltaTone } from "@/components/charts/stat-tile";
import type { IconName } from "@/components/icon";
import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";

export type ServiceSummary = components["schemas"]["ServiceSummary"];
export type HistorySummary = components["schemas"]["HistorySummary"];
export type HistorySeries = components["schemas"]["HistorySeries"];
export type HistoryLine = components["schemas"]["HistoryLine"];
export type Tile = components["schemas"]["HistoryTile"];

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
export function unitOf(unit: string): Unit {
  return UNITS.has(unit) ? (unit as Unit) : "count";
}

export function tileOf(
  summary: HistorySummary | undefined,
  key: Tile["key"]
): Tile | undefined {
  return summary?.tiles.find((t) => t.key === key);
}

// How far a figure moved against the range before. better says which way
// is good: "up" (requests), "down" (errors, latency) or "none" (load).
export function change(
  tile: Tile | undefined,
  better: "up" | "down" | "none"
): { text: string; tone: DeltaTone } | undefined {
  const value = tile?.value;
  const before = tile?.previous;
  if (!tile || value == null || before == null) return undefined;
  const diff = value - before;
  if (diff === 0) return { text: "flat", tone: "flat" };
  const unit = unitOf(tile.unit);
  const tone = (up: boolean): DeltaTone =>
    better === "none" ? "flat" : up === (better === "up") ? "good" : "bad";
  if (Math.abs(diff) < Math.max(Math.abs(before), Math.abs(value)) * 0.005) {
    return { text: "flat", tone: "flat" };
  }
  const sign = diff > 0 ? "+" : "−";
  let text: string;
  if (unit === "percent") {
    text = `${sign}${formatValue(Math.abs(diff), unit).replace("%", "")} pt`;
  } else if (unit === "ms" || unit === "bytes" || unit === "cores") {
    text = `${sign}${formatValue(Math.abs(diff), unit)}`;
  } else if (before === 0) {
    return undefined;
  } else {
    text = `${sign}${Math.round((Math.abs(diff) / Math.abs(before)) * 100)}%`;
  }
  return { text, tone: tone(diff > 0) };
}

const FAILED = new Set(["failed", "crashed"]);
const BUSY = new Set(["queued", "building", "deploying"]);

export type Health = { tone: Tone; icon: IconName; label: string };

// A project's health in one badge, from its services' newest deployments.
export function healthOf(
  services: readonly Pick<ServiceSummary, "name" | "status">[]
): Health {
  if (services.length === 0) {
    return { tone: "mute", icon: "empty", label: "No services" };
  }
  const failed = services.filter((s) => s.status && FAILED.has(s.status));
  if (failed.length > 0) {
    return { tone: "bad", icon: "bad", label: `${failed.length} failing` };
  }
  const busy = services.filter((s) => s.status && BUSY.has(s.status));
  if (busy.length > 0) {
    const name = busy.length === 1 ? busy[0]?.name : `${busy.length} services`;
    return { tone: "info", icon: "spinner", label: `${name} deploying` };
  }
  const up = services.filter((s) => s.status === "active").length;
  if (up === 0) {
    return { tone: "mute", icon: "unknown", label: "Not deployed yet" };
  }
  return {
    tone: "ok",
    icon: "copied",
    label: `${up} ${up === 1 ? "service" : "services"} up`
  };
}

// A service's state for a dot and a word.
export function serviceLook(status: string | null): {
  tone: Tone;
  word: string;
} {
  if (status === "active") return { tone: "ok", word: "Up" };
  if (status && FAILED.has(status)) return { tone: "bad", word: "Failed" };
  if (status && BUSY.has(status)) return { tone: "info", word: "Deploying" };
  if (status === "cancelled") return { tone: "mute", word: "Cancelled" };
  return { tone: "mute", word: "No deploys" };
}

export function shortDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleDateString("en-GB", {
    day: "numeric",
    month: "short",
    timeZone: "UTC"
  });
}
