import type { components } from "@/lib/api/schema";

export type Series = components["schemas"]["HistorySeries"];
type Points = Series["series"][number]["points"];

export const divide = (
  points: Points,
  by: number
): [number, number | null][] => {
  return points.map(([t, v]) => [t ?? 0, v == null ? null : v / by]);
};
