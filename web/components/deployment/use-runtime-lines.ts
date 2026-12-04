"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useMemo, useRef, useState } from "react";
import type { Filters } from "@/components/explorer/filters";
import { isLevel, type Level, levelOf } from "@/components/logs/levels";
import { lineIdentity, stamp } from "@/components/logs/model";
import type { OlderState } from "@/components/logs/older-bar";
import type { Deployment } from "@/components/service/deployment";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import type { Batch } from "@/lib/logs/book";

type LogView = components["schemas"]["LogView"];

export type Span = "15m" | "1h" | "6h" | "24h" | "7d" | "30d";
export const SPANS: [Span, string, number][] = [
  ["15m", "15 min", 900],
  ["1h", "1 hour", 3600],
  ["6h", "6 hours", 6 * 3600],
  ["24h", "24 hours", 86_400],
  ["7d", "7 days", 7 * 86_400],
  ["30d", "30 days", 30 * 86_400]
];
const PAGE = 100;
export const MAX_STORED = 2000; // stored rows the table pages to; the explorer has the rest
export const MAX_LIVE = 2000; // live lines held, shown or waiting
const MAX_SEEN = 20_000; // live identities remembered
const FLUSH = 250; // ms live lines gather before they are drawn, so a chatty service can't hold the page
// The catch-up between stored rows and live lines: once the first page is
// in and on each reconnect, after the wait for stored rows to land, at most
// CATCH_PAGES pages of CATCH rows. What it can't reach is said, not hidden.
const CATCH = 500;
const CATCH_PAGES = 3;
const CATCH_WAIT = 5000;
const MARGIN = 2000; // ms read back past the newest line held

export type Line = {
  id: string; // a stored row's cursor; "" when live
  key: string; // server, container, exact time, length and hash: shared with its twin
  own: string; // a live line's identity on its own source; "" when stored
  live: boolean;
  ts: string;
  ms: number;
  level: Level;
  message: string;
  server: string;
};

type Held = {
  fresh: Line[];
  waiting: Line[];
  dropped: { fresh: number; waiting: number };
};

// The shortest span that reaches back to when the deployment was made.
const spanFor = (d: Deployment): Span => {
  const ago = (Date.now() - Date.parse(d.created_at)) / 1000;
  return SPANS.find(([, , s]) => s >= ago)?.[0] ?? "30d";
};

const windowOf = (span: Span): { from: number; to: number } => {
  const seconds = SPANS.find(([s]) => s === span)?.[2] ?? 3600;
  const to = Math.ceil(Date.now() / 1000) + 1;
  return { from: to - seconds, to };
};

// A deployment's runtime lines, newest first: its stored rows over a span
// (filters), older pages as the reader scrolls, and while it runs, its
// containers' lines live on top (live), with a catch-up between the two.
export const useRuntimeLines = ({
  d,
  projectId,
  filters,
  live
}: {
  d: Deployment;
  projectId: number;
  filters: Filters;
  live: LogView | null;
}) => {
  const [span, setSpan] = useState<Span>(() => spanFor(d));
  // The window opens with the page and stays until Refresh or another span,
  // so neither a refocus nor the page's refresh shifts the pages read.
  const [pageWindow, setPageWindow] = useState(() => ({
    ...windowOf(spanFor(d)),
    generation: 0
  }));
  // Moves on every Refresh and every other span: a page of older rows
  // asked for before it is dropped when it comes.
  const epoch = useRef(0);
  const [following, setFollowing] = useState(true);
  const [older, setOlder] = useState<{
    lines: Line[];
    before?: string;
    state: OlderState;
  }>({ lines: [], state: "idle" });
  // Live lines, shown (fresh) or waiting for Load newer, and how many each
  // let go past MAX_LIVE: one state, so each change is one pure update.
  const [held, setHeld] = useState<Held>({
    fresh: [],
    waiting: [],
    dropped: { fresh: 0, waiting: 0 }
  });
  const { fresh, waiting, dropped } = held;
  const seen = useRef(new Set<string>());
  // Stored rows the catch-up read between the pages and the live lines,
  // for this window's generation, and the span it couldn't reach.
  const [newer, setNewer] = useState<{
    generation: number;
    lines: Line[];
    gap: { from: number; to: number } | null;
  }>({ generation: 0, lines: [], gap: null });

  const first = useQuery(
    pinned(
      queries.runQuery(projectId, {
        ...filters,
        from: pageWindow.from,
        to: pageWindow.to,
        limit: PAGE
      }),
      pageWindow.generation
    )
  );
  const paged = useMemo(
    () => (first.data?.rows ?? []).map(lineOf).filter(isLine),
    [first.data]
  );

  const reset = (next: Span, generation: number) => {
    epoch.current++;
    setSpan(next);
    setPageWindow({ ...windowOf(next), generation });
    setOlder({ lines: [], state: "idle" });
  };
  const pick = (next: Span) => reset(next, pageWindow.generation);
  // Live lines stay: the new page may not reach the newest of them yet.
  const refresh = () => reset(span, pageWindow.generation + 1);

  const caught = newer.generation === pageWindow.generation ? newer : null;
  const caughtLines = caught?.lines;
  const stored = useMemo(() => {
    const heldIds = new Set([...paged, ...older.lines].map((l) => l.id));
    return [
      ...(caughtLines?.filter((l) => !heldIds.has(l.id)) ?? []),
      ...paged
    ];
  }, [caughtLines, paged, older.lines]);

  const client = useQueryClient();
  const count = stored.length + older.lines.length;
  const before = older.lines.length ? older.before : first.data?.before;
  const full = count >= MAX_STORED;
  const loadOlder = async () => {
    if (!before || full || older.state === "loading") return;
    const asked = epoch.current;
    const held = stored.map((l) => l.id);
    setOlder((o) => ({ ...o, state: "loading" }));
    try {
      const page = await client.fetchQuery(
        pinned(
          queries.runQuery(projectId, {
            ...filters,
            from: pageWindow.from,
            to: pageWindow.to,
            before,
            limit: PAGE
          }),
          pageWindow.generation
        )
      );
      // Another span or a Refresh since: this page is of a window gone.
      if (epoch.current !== asked) return;
      // Rows held already (the catch-up can read back past the first
      // page) aren't added twice.
      setOlder((o) => {
        const ids = new Set([...held, ...o.lines.map((l) => l.id)]);
        return {
          lines: [
            ...o.lines,
            ...page.rows
              .map(lineOf)
              .filter(isLine)
              .filter((l) => !ids.has(l.id))
          ],
          before: page.before,
          state: "idle"
        };
      });
    } catch {
      if (epoch.current !== asked) return;
      setOlder((o) => ({ ...o, state: "failed" }));
    }
  };

  // Live lines gather in buffer and go in together, FLUSH ms apart. Paused,
  // they wait for Load newer. Each list keeps the newest MAX_LIVE and counts
  // what it let go.
  const buffer = useRef<{
    lines: Line[];
    timer: ReturnType<typeof setTimeout> | null;
  }>({ lines: [], timer: null });
  const followingNow = useRef(following);
  useEffect(() => {
    followingNow.current = following;
  });
  const flush = () => {
    const b = buffer.current;
    if (b.timer) clearTimeout(b.timer);
    b.timer = null;
    if (!b.lines.length) return;
    // Newest first, as the lists hold them.
    const lines = b.lines.reverse();
    b.lines = [];
    const which = followingNow.current ? "fresh" : "waiting";
    setHeld((h) => {
      const next = [...lines, ...h[which]];
      const over = Math.max(0, next.length - MAX_LIVE);
      return {
        ...h,
        [which]: next.slice(0, MAX_LIVE),
        dropped: { ...h.dropped, [which]: h.dropped[which] + over }
      };
    });
  };
  const flushRef = useRef(flush);
  useEffect(() => {
    flushRef.current = flush;
  });

  const sources = new Map(live?.sources.map((s) => [s.id, s]) ?? []);
  const received = (data: unknown) => {
    const batch = data as Batch;
    const source = sources.get(batch.source);
    if (source == null || !batch.lines?.length) return;
    const server = source.server;
    const replica = source.container_id.slice(0, 12);
    const b = buffer.current;
    for (const raw of batch.lines) {
      const at = stamp(raw.t);
      const identity = lineIdentity(at?.exact ?? raw.t, raw.m);
      const own = `${batch.source}|${identity}`;
      if (seen.current.has(own)) continue;
      seen.current.add(own);
      if (seen.current.size > MAX_SEEN) {
        const oldest = seen.current.values().next().value;
        if (oldest !== undefined) seen.current.delete(oldest);
      }
      const stream = raw.s === "err" ? "err" : "out";
      b.lines.push({
        id: "",
        key: `${server}|${replica}|${identity}`,
        own,
        live: true,
        ts: raw.t,
        ms: at?.key ?? Date.now(),
        level: levelOf(raw.m, stream),
        message: raw.m,
        server
      });
    }
    if (b.lines.length && !b.timer)
      b.timer = setTimeout(() => flushRef.current(), FLUSH);
  };
  const resume = () => {
    flush();
    setHeld((h) => {
      const next = [...h.waiting, ...h.fresh];
      return {
        fresh: next.slice(0, MAX_LIVE),
        waiting: [],
        dropped: {
          fresh:
            h.dropped.fresh +
            h.dropped.waiting +
            Math.max(0, next.length - MAX_LIVE),
          waiting: 0
        }
      };
    });
  };
  // Live on, or paused: what came before the switch goes where it would
  // have gone then.
  const follow = (next: boolean) => {
    if (next === following) return;
    if (next) resume();
    else flush();
    followingNow.current = next;
    setFollowing(next);
  };

  // The catch-up. A gap opens between the newest stored row and the live
  // lines when more lines than the agent's backlog land before the page
  // opens or while the stream is down. Once the first page is in, and on
  // each reconnect, it reads the rows from the newest line held until the
  // oldest live line after it: newest first, bounded, the histogram skipped.
  // A Refresh, another span or leaving the page drops what's in flight.
  const alive = useRef(true);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => {
    alive.current = true;
    const b = buffer.current;
    return () => {
      alive.current = false;
      if (timer.current) clearTimeout(timer.current);
      if (b.timer) clearTimeout(b.timer);
      b.timer = null;
    };
  }, []);
  const latest = useRef({
    generation: pageWindow.generation,
    lines: [] as Line[],
    floor: Number.NEGATIVE_INFINITY
  });
  useEffect(() => {
    latest.current = {
      generation: pageWindow.generation,
      lines: [...fresh, ...waiting, ...stored],
      // The first page holds every row from its oldest on: a catch-up
      // never reads before it.
      floor: paged.at(-1)?.ms ?? Number.NEGATIVE_INFINITY
    };
  });
  const catchUp = async (mark: number, generation: number) => {
    const now = latest.current;
    if (!alive.current || now.generation !== generation) return;
    let after = Number.POSITIVE_INFINITY;
    for (const l of now.lines)
      if (l.live && l.ms > mark) after = Math.min(after, l.ms);
    const from = Math.floor(Math.max(mark - MARGIN, now.floor) / 1000);
    const to = Number.isFinite(after)
      ? Math.floor(after / 1000) + 1
      : Math.ceil(Date.now() / 1000) + 60;
    if (to <= from) return;
    const read: Line[] = [];
    let cursor: string | undefined;
    let done = false;
    try {
      for (let i = 0; i < CATCH_PAGES; i++) {
        const page = await client.fetchQuery({
          ...queries.runQuery(projectId, {
            ...filters,
            from,
            to,
            before: cursor,
            limit: CATCH,
            histogram: false
          }),
          staleTime: 0,
          gcTime: 0
        });
        if (!alive.current || latest.current.generation !== generation) return;
        read.push(...page.rows.map(lineOf).filter(isLine));
        cursor = page.before;
        if (!cursor) {
          done = true;
          break;
        }
      }
    } catch {
      if (!alive.current || latest.current.generation !== generation) return;
    }
    const oldestRead = read.at(-1)?.ms ?? null;
    setNewer((n) => {
      const was = n.generation === generation ? n : null;
      const ids = new Set(was?.lines.map((l) => l.id));
      const lines = [
        ...(was?.lines ?? []),
        ...read.filter((l) => !ids.has(l.id))
      ]
        .sort((a, b) => b.ms - a.ms)
        .slice(0, MAX_STORED);
      const gap = done
        ? (was?.gap ?? null)
        : {
            from: mark,
            to: oldestRead ?? (Number.isFinite(after) ? after : Date.now())
          };
      return { generation, lines, gap };
    });
  };
  const schedule = (mark: number) => {
    if (!live) return;
    if (timer.current) clearTimeout(timer.current);
    const generation = pageWindow.generation;
    timer.current = setTimeout(() => {
      timer.current = null;
      void catchUp(mark, generation);
    }, CATCH_WAIT);
  };
  const scheduleRef = useRef(schedule);
  useEffect(() => {
    scheduleRef.current = schedule;
  });
  const firstData = first.data;
  useEffect(() => {
    if (!firstData) return;
    const newest = firstData.rows.map(lineOf).find(isLine);
    scheduleRef.current(newest?.ms ?? firstData.from * 1000);
  }, [firstData]);
  // Reconnected: bridge from the newest line held when it dropped.
  const connected = () => {
    if (!first.data) return;
    let mark = Number.NEGATIVE_INFINITY;
    for (const l of latest.current.lines) mark = Math.max(mark, l.ms);
    if (Number.isFinite(mark)) schedule(mark);
  };

  // A live line a stored row stands for is not shown twice: one live line
  // to one stored row, so two replicas' identical lines both stay. The rest
  // go in by time, newest first. True twins (one row read twice) show once.
  // While older stored rows are still to load, a live line older than the
  // oldest one held waits for them, so the two don't interleave.
  const lines = useMemo(() => {
    const twins = new Map<string, number>();
    let floor = Number.NEGATIVE_INFINITY;
    for (const l of [...stored, ...older.lines]) {
      twins.set(l.key, (twins.get(l.key) ?? 0) + 1);
      if (before)
        floor =
          floor === Number.NEGATIVE_INFINITY ? l.ms : Math.min(floor, l.ms);
    }
    const current = fresh.filter((l) => {
      const n = twins.get(l.key) ?? 0;
      if (n > 0) twins.set(l.key, n - 1);
      return n === 0 && l.ms >= floor;
    });
    const keys = new Set<string>();
    return [...current, ...stored, ...older.lines]
      .filter((l) => {
        const key = rowKey(l);
        if (keys.has(key)) return false;
        keys.add(key);
        return true;
      })
      .sort((a, b) => b.ms - a.ms);
  }, [fresh, stored, older.lines, before]);

  const total = first.data
    ? first.data.histogram.buckets.reduce(
        (n, b) => n + Object.values(b.counts).reduce((a, c) => a + c, 0),
        0
      )
    : null;

  return {
    span,
    pick,
    refresh,
    first,
    lines,
    total,
    before,
    full,
    older: older.state,
    loadOlder,
    following,
    follow,
    resume,
    waiting: waiting.length,
    dropped,
    gap: caught?.gap ?? null,
    received,
    connected
  };
};

// A line's key among the rows drawn: a live line's identity on its source,
// a stored row's cursor (its identity when it has none).
export const rowKey = (l: Line): string => {
  return l.live ? `l:${l.own}` : `s:${l.id || l.key}`;
};

const lineOf = (raw: Record<string, unknown>): Line | null => {
  const id = typeof raw.id === "string" ? raw.id : "";
  const ts = typeof raw.ts === "string" ? raw.ts : "";
  const at = stamp(ts);
  if (!at) return null;
  const server = typeof raw.server === "string" ? raw.server : "";
  const replica = typeof raw.replica === "string" ? raw.replica : "";
  const message = typeof raw.message === "string" ? raw.message : "";
  const stream = raw.stream === "stderr" ? "err" : "out";
  return {
    id,
    key: `${server}|${replica}|${lineIdentity(at.exact, message)}`,
    own: "",
    live: false,
    ts,
    ms: at.key,
    level: isLevel(raw.level) ? raw.level : levelOf(message, stream),
    message,
    server
  };
};

const isLine = (l: Line | null): l is Line => l != null;

// A stored page is read once for the window shown: no refetch on focus or
// on the page's refresh. Refresh reads it again under a new generation.
const pinned = <T extends { queryKey: readonly unknown[] }>(
  options: T,
  generation: number
) => {
  return {
    ...options,
    queryKey: ["deployment-logs", generation, ...options.queryKey.slice(2)],
    staleTime: Number.POSITIVE_INFINITY,
    refetchOnWindowFocus: false
  };
};
