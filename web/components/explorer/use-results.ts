"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { type QueryResult, queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import type { Filters } from "./filters";
import { groupOf, type Row } from "./model";

type QueryRequest = components["schemas"]["QueryRequest"];

// A run: the filters and the range it reads, in Unix seconds.
// relative is the preset's length when the range ends now, so newer rows
// slide the window along; a custom range stays put. at is when it was asked
// for (in milliseconds): asking again is a new run, even over the same range.
export type Run = {
  filters: Filters;
  from: number;
  to: number;
  relative: number | null;
  at: number;
};

const PAGE = 100;
// Rows the table keeps. Past it, adding at the top lets the oldest go (and
// says so); scrolling down lets the newest go, and the top offers them back.
const MAX_ROWS = 10_000;
// New rows held behind the pill while the table is scrolled down. Past it,
// live stops reading rows and the pill runs the read again.
const MAX_PENDING = 1000;
// How far before the newest row shown a newer read looks again, for rows a
// slower agent ships after newer ones from another server.
const OVERLAP = 10;

type Extra = {
  key: string;
  // Every row shown, newest first; null until a page is added to the first.
  rows: Row[] | null;
  // Newer rows held back while the table is scrolled down.
  pending: Row[];
  // More new rows came than are held, or than two pages read: the rows
  // between are not read, and showing them runs the read again.
  overflow: boolean;
  // The newest rows were let go while scrolling down: the top isn't the
  // newest, and live stops adding to it.
  cut: boolean;
  // Older rows let go at the end since the last read of older rows.
  dropped: number;
  // The cursor for older rows, and whether the range's start is reached.
  older: { cursor: string | undefined; done: boolean; oldest?: number } | null;
  // The answer the histogram, range and warnings come from: the first
  // page's, then slid along and counted up by live, and read again now and
  // then.
  latest: QueryResult | null;
  // The rows latest's histogram already counts; null: the first page's.
  counted: Counted | null;
  olderState: "idle" | "loading" | "failed";
  newerState: "idle" | "loading" | "failed";
};

const fresh = (key: string): Extra => ({
  key,
  rows: null,
  pending: [],
  overflow: false,
  cut: false,
  dropped: 0,
  older: null,
  latest: null,
  counted: null,
  olderState: "idle",
  newerState: "idle"
});

const nowS = () => Math.floor(Date.now() / 1000);
const idOf = (row: Row) => String(row.id);

// A row's time as text that sorts: RFC 3339 in UTC with nine digits of
// fraction (the API trims trailing zeros).
const tsKey = (row: Row): string => {
  const ts = typeof row.ts === "string" ? row.ts : "";
  const [whole = "", fraction = ""] = ts.replace(/Z$/, "").split(".");
  return `${whole}.${fraction.padEnd(9, "0")}`;
};

const secondsOf = (row: Row) =>
  Math.floor(Date.parse(typeof row.ts === "string" ? row.ts : "") / 1000);

// Newest first; rows at the same time keep their order.
const newestFirst = (rows: Row[]) =>
  rows
    .map((row, i) => ({ row, i, k: tsKey(row) }))
    .sort((a, b) => (a.k === b.k ? a.i - b.i : a.k < b.k ? 1 : -1))
    .map((x) => x.row);

// The rows of page not already in known. Identical rows share an id, so
// each id counts: a page with two of a row adds one when one is known.
const surplus = (known: Row[], page: Row[]): Row[] => {
  const have = new Map<string, number>();
  for (const row of known) have.set(idOf(row), (have.get(idOf(row)) ?? 0) + 1);
  return page.filter((row) => {
    const n = have.get(idOf(row)) ?? 0;
    if (n > 0) have.set(idOf(row), n - 1);
    return n === 0;
  });
};

// Which rows a histogram already counts. A read of it also reads the
// newest rows ClickHouse holds then: ids are those rows (and every row live
// has counted since), and every row at or before floor (the oldest of them,
// when there were more) is in it too. A row's own time decides, not the
// browser's clock, so a late agent or a skewed clock can't make a row count
// twice or not at all.
type Counted = { ids: Map<string, string>; floor: string | null };

const countedOf = (rows: Row[], more: boolean): Counted => {
  const last = rows.at(-1);
  return {
    ids: new Map(rows.map((row) => [idOf(row), tsKey(row)])),
    floor: more && last ? tsKey(last) : null
  };
};

const keyOfSeconds = (s: number) =>
  `${new Date(s * 1000).toISOString().slice(0, 19)}.000000000`;

// The answer slid to window and with rows counted into its histogram, the
// ones counted not already: steps past the end are added, steps before the
// start dropped, and so are the ids before it.
const advance = (
  base: QueryResult,
  window: { from: number; to: number } | null,
  rows: Row[],
  was: Counted
): { answer: QueryResult; counted: Counted } => {
  const step = base.histogram.step;
  let buckets = base.histogram.buckets.map((b) => ({
    t: b.t,
    counts: { ...b.counts }
  }));
  if (window && buckets.length && step > 0) {
    let last = buckets[buckets.length - 1]?.t ?? window.to;
    while (last + step < window.to) {
      last += step;
      buckets.push({ t: last, counts: {} });
    }
    buckets = buckets.filter((b) => b.t + step > window.from);
  }
  const ids = new Map(was.ids);
  if (window) {
    const from = keyOfSeconds(window.from);
    for (const [id, k] of ids) if (k < from) ids.delete(id);
  }
  const start = buckets[0]?.t;
  for (const row of rows) {
    const k = tsKey(row);
    if ((was.floor !== null && k <= was.floor) || ids.has(idOf(row))) continue;
    ids.set(idOf(row), k);
    if (start === undefined || step <= 0) continue;
    const b = buckets[Math.floor((secondsOf(row) - start) / step)];
    if (!b) continue;
    const g = groupOf(row, base.source);
    b.counts[g] = (b.counts[g] ?? 0) + 1;
  }
  return {
    answer: {
      ...base,
      from: window?.from ?? base.from,
      to: window?.to ?? base.to,
      histogram: { ...base.histogram, buckets }
    },
    counted: { ids, floor: was.floor }
  };
};

// Lets go of the rows before from, once the window has slid past them; the
// start of the range is then reached.
const slide = (e: Extra, from: number): Extra => {
  const rows = e.rows;
  if (!rows?.length) return e;
  const kept = rows.filter((row) => secondsOf(row) >= from);
  if (kept.length === rows.length) return e;
  return {
    ...e,
    rows: kept,
    dropped: 0,
    older: { cursor: undefined, done: true, oldest: from }
  };
};

// Keeps the newest MAX_ROWS; the cursor for older rows becomes the oldest
// kept row's id, and the count of rows let go grows.
const trim = (e: Extra): Extra => {
  const rows = e.rows;
  if (!rows || rows.length <= MAX_ROWS) return e;
  const kept = rows.slice(0, MAX_ROWS);
  const last = kept.at(-1);
  return {
    ...e,
    rows: kept,
    dropped: e.dropped + rows.length - MAX_ROWS,
    older: { cursor: last ? idOf(last) : undefined, done: false }
  };
};

// useResults reads a run's first page, then older pages as the table
// scrolls and newer ones when asked (Load newer, or live). Pages past the
// first skip the histogram: live counts its new rows into it, and reads it
// again only when asked (refreshHistogram).
export const useResults = (projectId: string, run: Run | null) => {
  const body = run
    ? { ...run.filters, from: run.from, to: run.to, limit: PAGE }
    : { source: "logs" as const, from: 0, to: 0, limit: PAGE };
  const asked = JSON.stringify(body);
  // The run's key takes in when it was asked for, so the same filters over
  // the same range, run again, starts over: its pages, held rows and cut
  // are let go. The request itself is the same, so the cache has its key
  // already and is told to read again.
  const key = `${asked}\n${run?.at ?? 0}`;
  const first = useQuery({
    ...queries.runQuery(projectId, body),
    enabled: run !== null,
    refetchOnWindowFocus: false
  });
  const { refetch } = first;
  const last = useRef({ asked, key });
  useEffect(() => {
    const was = last.current;
    last.current = { asked, key };
    if (run !== null && was.asked === asked && was.key !== key) void refetch();
  }, [asked, key, run, refetch]);
  const [stored, setExtra] = useState<Extra>(() => fresh(key));
  const extra = stored.key === key ? stored : fresh(key);
  // While the answer is being read again, the one on screen is the last
  // run's: nothing is added to it.
  const current =
    first.isPlaceholderData || first.isFetching ? undefined : first.data;

  // What the latest render knows, for the reads that finish later.
  const now = useRef({ key, extra, current, run });
  useEffect(() => {
    now.current = { key, extra, current, run };
  });

  // A read's change, for the run it was made for: a read that finishes
  // after another run started changes nothing.
  const update = useCallback(
    (forKey: string, change: (e: Extra) => Extra) =>
      setExtra((e) =>
        e.key === forKey
          ? change(e)
          : forKey === now.current.key
            ? change(fresh(forKey))
            : e
      ),
    []
  );

  // Reads past the first page go through the query client, so a lapsed
  // session sends the person to sign in like every other read; each has its
  // own range and none is read twice, so none is kept (gcTime 0).
  const client = useQueryClient();
  const read = useCallback(
    (request: QueryRequest) =>
      client.fetchQuery({
        ...queries.runQuery(projectId, request),
        gcTime: 0
      }),
    [client, projectId]
  );

  // While a new run loads, the last one's answer stays on screen (stale).
  const rows = extra.rows ?? first.data?.rows ?? [];
  const answer = extra.latest ?? first.data;
  const older = extra.older ?? {
    cursor: current?.before,
    done: current ? !current.before : false,
    oldest: current?.oldest
  };

  const loadOlder = useCallback(async () => {
    const { key: k, extra: e, current: c, run: r } = now.current;
    if (!c || !r || e.olderState === "loading") return;
    const o = e.older ?? { cursor: c.before, done: !c.before };
    if (o.done || !o.cursor) return;
    const span = e.latest ?? c;
    update(k, (x) => ({ ...x, olderState: "loading" }));
    try {
      const page = await read({
        ...r.filters,
        from: span.from,
        to: span.to,
        before: o.cursor,
        limit: PAGE,
        histogram: false
      });
      update(k, (x) => {
        const base = x.rows ?? c.rows;
        let all = [...base, ...surplus(base, page.rows)];
        let cut = x.cut;
        // Too many: the newest go, and the top offers them back.
        if (all.length > MAX_ROWS) {
          all = all.slice(all.length - MAX_ROWS);
          cut = true;
        }
        return {
          ...x,
          rows: all,
          cut,
          pending: cut ? [] : x.pending,
          overflow: cut ? false : x.overflow,
          dropped: 0,
          older: {
            cursor: page.before,
            done: !page.before,
            oldest: page.oldest
          },
          olderState: "idle"
        };
      });
    } catch {
      update(k, (x) => ({ ...x, olderState: "failed" }));
    }
  }, [read, update]);

  // loadNewer reads the rows newer than the newest shown, in one read of
  // the last few seconds and the ones since (and one more page when that is
  // full), and puts them in place, or holds them back when hold says so.
  const loadNewer = useCallback(
    async (hold: boolean): Promise<void> => {
      const { key: k, extra: e, current: c, run: r } = now.current;
      if (!c || !r || e.newerState === "loading" || e.cut || e.overflow) return;
      update(k, (x) => ({ ...x, newerState: "loading" }));
      try {
        const t = nowS();
        const window = r.relative
          ? { from: t - r.relative, to: t + 1 }
          : { from: r.from, to: r.to };
        const top = e.pending[0] ?? (e.rows ?? c.rows)[0];
        const topS = top ? secondsOf(top) : null;
        const ask = { ...r.filters, to: window.to, histogram: false };
        // The last few seconds before the newest row, and everything since.
        const recent = await read({
          ...ask,
          from:
            topS === null
              ? window.from
              : Math.min(Math.max(window.from, topS - OVERLAP), window.to - 1),
          limit: PAGE
        });
        // With older rows still unread, a row older than the oldest shown
        // belongs to them, not here.
        const last = (e.rows ?? c.rows).at(-1);
        const bottom =
          (e.older ?? { done: !c.before }).done || !last ? null : tsKey(last);
        const below = (row: Row) => bottom !== null && tsKey(row) < bottom;
        let found = recent.rows.filter((row) => !below(row));
        let gap = false;
        if (top && topS !== null && recent.rows.length >= PAGE) {
          // A full page: read on from the newest row shown.
          const next = await read({
            ...ask,
            from: Math.min(Math.max(window.from, topS - 1), window.to - 1),
            after: idOf(top),
            limit: PAGE
          });
          found = [...found, ...surplus(found, next.rows)];
          // after has no "more": a full page may stop short of the newest.
          // Rows are left unread only when the two pages don't meet.
          const reached = newestFirst(next.rows)[0];
          const oldest = newestFirst(recent.rows).at(-1);
          gap =
            next.rows.length >= PAGE &&
            reached !== undefined &&
            oldest !== undefined &&
            tsKey(reached) < tsKey(oldest);
        }
        update(k, (x) => {
          const base = x.rows ?? c.rows;
          const known = [...x.pending, ...base];
          const added = surplus(known, found);
          // Only the rows kept (shown or held) are counted into the
          // histogram; those let go are left to its next read.
          const keep = (kept: Row[], change: Partial<Extra>): Extra => {
            const { answer, counted } = advance(
              x.latest ?? c,
              r.relative ? window : null,
              kept,
              x.counted ?? countedOf(c.rows, !!c.before)
            );
            return {
              ...x,
              ...change,
              latest: answer,
              counted,
              newerState: "idle"
            };
          };
          if (gap) {
            // More came than two pages: the rows between aren't read.
            if (hold) return keep([], { overflow: true });
            const rows = newestFirst(recent.rows);
            const last = rows.at(-1);
            return keep(surplus(known, recent.rows), {
              rows,
              pending: [],
              dropped: 0,
              older: { cursor: last ? idOf(last) : undefined, done: false }
            });
          }
          if (hold) {
            const pending = newestFirst([...added, ...x.pending]);
            if (pending.length <= MAX_PENDING) return keep(added, { pending });
            const held = pending.slice(0, MAX_PENDING);
            return keep(surplus(x.pending, held), {
              pending: held,
              overflow: true
            });
          }
          const shown = keep(added, {
            rows: newestFirst([...added, ...x.pending, ...base]),
            pending: []
          });
          return trim(slide(shown, shown.latest?.from ?? window.from));
        });
      } catch {
        update(k, (x) => ({ ...x, newerState: "failed" }));
      }
    },
    [read, update]
  );

  // Reads the histogram again over the window as it is now, in place of
  // the one live has been counting.
  const refreshHistogram = useCallback(async () => {
    const { key: k, current: c, run: r } = now.current;
    if (!c || !r) return;
    const t = nowS();
    const window = r.relative
      ? { from: t - r.relative, to: t + 1 }
      : { from: r.from, to: r.to };
    try {
      // The newest rows come with it, to tell which rows it counts.
      const page = await read({ ...r.filters, ...window, limit: PAGE });
      update(k, (x) =>
        slide(
          {
            ...x,
            latest: { ...page, rows: [] },
            counted: countedOf(page.rows, !!page.before)
          },
          page.from
        )
      );
    } catch {
      // The next read tries again.
    }
  }, [read, update]);

  // Shows the rows held back, at the top.
  const showPending = useCallback(() => {
    const { key: k, current: c } = now.current;
    if (!c) return;
    update(k, (x) =>
      trim({
        ...x,
        rows: newestFirst([...x.pending, ...(x.rows ?? c.rows)]),
        pending: []
      })
    );
  }, [update]);

  return {
    key,
    first,
    current,
    stale: first.isPlaceholderData || first.isRefetching,
    rows,
    answer,
    older,
    pending: extra.pending.length,
    overflow: extra.overflow,
    cut: extra.cut,
    dropped: extra.dropped,
    olderState: extra.olderState,
    newerState: extra.newerState,
    loadOlder,
    loadNewer,
    refreshHistogram,
    showPending
  };
};
