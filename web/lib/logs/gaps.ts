// Lines one source sent while the socket was down, and that nothing brought: between two times.
export type Gap = { source: string; from: number; to: number };

export type Links = {
  // Each source's newest line, by its time.
  last: Readonly<Record<string, number>>;
  // Of those, the ones not yet joined to what came before the socket dropped.
  apart: Readonly<Record<string, number>>;
  gaps: readonly Gap[];
};

export const noLinks: Links = { last: {}, apart: {}, gaps: [] };

export const dropped = (links: Links): Links => ({
  ...links,
  apart: links.last
});

// Back on the line, a source first sends its newest 200 lines again. Reaching back to the last line
// held, they left nothing out; starting after it, there may be lines between.
export const heard = (
  links: Links,
  source: string,
  times: readonly number[]
): Links => {
  const first = Math.min(...times);
  const last = {
    ...links.last,
    [source]: Math.max(links.last[source] ?? 0, ...times)
  };
  const from = links.apart[source];
  if (from === undefined) return { ...links, last };
  const known = links.gaps.find((g) => g.source === source && g.from === from);
  const others = links.gaps.filter((g) => g !== known);
  if (first <= from) {
    const { [source]: _, ...apart } = links.apart;
    return { last, apart, gaps: others };
  }
  // A line sent live can come before the ones sent again.
  const to = Math.min(first, known?.to ?? first);
  if (to === known?.to) return { ...links, last };
  return { ...links, last, gaps: [...others, { source, from, to }] };
};
