import type { components } from "@/lib/api/schema";

export type Series = components["schemas"]["HistorySeries"];
export type Warning = components["schemas"]["HistoryWarning"];
type Line = Series["series"][number];

type Points = Line["points"];

// The mean of a line's values, ignoring gaps; null when it has none.
export const mean = (points: Points): number | null => {
  let sum = 0;
  let n = 0;
  for (const [, v] of points) {
    if (v == null) continue;
    sum += v;
    n++;
  }
  return n > 0 ? sum / n : null;
};

// A requests line's average a minute over the answer's range, as every page
// says "avg/min": the requests it holds (each step's rate times the minutes
// it ran; the last step is still running) divided by the range's minutes.
// The same figure as a summary's total over the same range. null when the
// line has no values.
export const averageRate = (
  points: Points,
  answer: Pick<Series, "from" | "to" | "step">
): number | null => {
  const now = Date.now() / 1000;
  let count = 0;
  let seen = false;
  for (const [t, v] of points) {
    if (t == null || v == null) continue;
    seen = true;
    count += (v * Math.min(answer.step, Math.max(now - t, 1))) / 60;
  }
  if (!seen) return null;
  return count / Math.max((answer.to - answer.from) / 60, 1);
};

// A line's mean weighted by another's (the requests in each step), so a busy
// minute counts for more than a quiet one. Both lines share their times.
export const weightedMean = (
  points: Points,
  weights: Points
): number | null => {
  const weight = new Map<number, number>();
  for (const [t, v] of weights) if (t != null && v != null) weight.set(t, v);
  let sum = 0;
  let total = 0;
  for (const [t, v] of points) {
    const w = t == null ? undefined : weight.get(t);
    if (v == null || w == null) continue;
    sum += v * w;
    total += w;
  }
  return total > 0 ? sum / total : null;
};

// A line's values divided by a number (bytes per step into bytes a second).
export const divide = (
  points: Points,
  by: number
): [number, number | null][] => {
  return points.map(([t, v]) => [t ?? 0, v == null ? null : v / by]);
};

// The messages of the warnings that say a range was cut to what is kept:
// "http is kept for 14 days".
export const shortenedMessages = (
  warnings: readonly Warning[] | undefined
): string[] => {
  const out: string[] = [];
  for (const w of warnings ?? []) {
    if (w.code === "W_RANGE_SHORTENED" && !out.includes(w.message)) {
      out.push(w.message);
    }
  }
  return out;
};

// How a panel names its window: the range asked, or "last N days" when the
// answer says only that much is kept.
export const windowLabel = (
  range: string,
  warnings: readonly Warning[] | undefined
): string => {
  const days = (warnings ?? [])
    .filter((w) => w.code === "W_RANGE_SHORTENED")
    .map((w) => w.days)
    .filter((d): d is number => d !== undefined);
  return days.length > 0 ? `last ${Math.min(...days)} days` : range;
};
