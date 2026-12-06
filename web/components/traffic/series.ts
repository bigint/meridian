import type { components } from "@/lib/api/schema";

export type Series = components["schemas"]["HistorySeries"];
type Points = Series["series"][number]["points"];

// A line's values divided by a number (bytes per step into bytes a second).
export const divide = (
  points: Points,
  by: number
): [number, number | null][] => {
  return points.map(([t, v]) => [t ?? 0, v == null ? null : v / by]);
};
