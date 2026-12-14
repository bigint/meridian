import { formatNumber, pluralize } from "@/lib/text";
import { type Filter, matches, type Row } from "./model";

export const drawRows = (rows: Row[], filter: Filter) => {
  const counts = { all: 0, error: 0, warn: 0 };
  let stored = 0;
  const refused = new Set<string>();
  for (const row of rows) {
    if (row.notice === "refused") refused.add(row.origin.key);
    if (row.notice) continue;
    counts.all++;
    if (row.level === "error") counts.error++;
    if (row.level === "warn") counts.warn++;
    if (row.stored) stored++;
  }
  const shown = rows.filter((row) => matches(row, filter));
  let storedShown = 0;
  let firstLive: Row | undefined;
  for (const row of shown) {
    if (row.stored) storedShown++;
    else if (!row.notice) firstLive ??= row;
  }
  return { counts, stored, refused, shown, storedShown, firstLive };
};

export const shownNoteOf = ({
  shown,
  storedShown,
  keeps,
  deferredQuery,
  query
}: {
  shown: number;
  storedShown: number;
  keeps: boolean;
  deferredQuery: string;
  query: string;
}) =>
  [
    `${pluralize(shown, "line")} shown`,
    keeps &&
      `${formatNumber(storedShown)} stored, ${formatNumber(shown - storedShown)} live`,
    deferredQuery && `${formatNumber(shown)} match “${query.trim()}”`
  ]
    .filter(Boolean)
    .join(" · ");
