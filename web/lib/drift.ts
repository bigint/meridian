import type { DriftState } from "@/lib/api/types";

export const LABELS: Record<DriftState, string> = {
  in_sync: "In sync",
  missing: "Missing",
  stray: "Stray",
  stale: "Stale",
  unknown: "Unknown"
};
