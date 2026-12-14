import type { HistorySeries } from "@/lib/api/types";

export type Series = HistorySeries;
type Points = Series["series"][number]["points"];

export const divide = (
  points: Points,
  by: number
): [number, number | null][] => {
  return points.map(([t, v]) => [t ?? 0, v == null ? null : v / by]);
};
