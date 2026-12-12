import type { Segment } from "./ansi";

type Range = [number, number];

interface MarkedRun {
  classes: readonly string[];
  parts: { text: string; mark: boolean }[];
}

const MAX_MARKS = 200;

// Never changes the length, so offsets from the lowered copy point into the original.
export const lowerOf = (text: string): string => {
  const lower = text.toLowerCase();
  if (lower.length === text.length) return lower;
  return Array.from(text, (character) => {
    const small = character.toLowerCase();
    return small.length === character.length ? small : character;
  }).join("");
};

export const matchRanges = (lower: string, query: string): Range[] => {
  const ranges: Range[] = [];
  for (
    let from = lower.indexOf(query);
    from !== -1 && ranges.length < MAX_MARKS;
    from = lower.indexOf(query, from + query.length)
  ) {
    ranges.push([from, from + query.length]);
  }
  return ranges;
};

export const markRuns = (
  segments: readonly Segment[],
  ranges: readonly Range[]
): MarkedRun[] => {
  const runs: MarkedRun[] = [];
  let offset = 0;

  for (const { text, classes } of segments) {
    const parts: MarkedRun["parts"] = [];
    let cursor = 0;

    for (const [from, to] of ranges) {
      const start = Math.max(from - offset, cursor),
        stop = Math.min(to - offset, text.length);
      if (stop <= start) continue;
      if (start > cursor)
        parts.push({ text: text.slice(cursor, start), mark: false });
      parts.push({ text: text.slice(start, stop), mark: true });
      cursor = stop;
    }
    if (cursor < text.length)
      parts.push({ text: text.slice(cursor), mark: false });
    runs.push({ classes, parts });
    offset += text.length;
  }
  return runs;
};
