"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useRef,
  useState
} from "react";
import { historyCode } from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { Spinner } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { LivePill, type LiveTone } from "@/components/ui/live-pill";
import { Appear } from "@/components/ui/reveal";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import type { Batch } from "@/lib/logs/book";
import { useLive } from "@/lib/use-live";
import { LogLine } from "./log-line";
import {
  type Filter,
  Ledger,
  MAX_ROWS,
  matches,
  stamp,
  utcClock
} from "./model";
import {
  chipClass,
  ExplorerLink,
  LiveOnlyNote,
  quoted,
  tagClass
} from "./parts";

type LogView = components["schemas"]["LogView"];

// Where the stored rows stand: none asked for, on their way, read, or not
// to be had (history off, ClickHouse not answering, another failure).
type HistoryMode =
  | "none"
  | "loading"
  | "stored"
  | "off"
  | "unavailable"
  | "error";

type Counts = {
  shown: number;
  total: number;
  stored: number;
  live: number;
};

const PAGE = 500; // stored rows a page
const CATCH_UP = 1000; // stored rows a catch-up page reads
const CATCH_UP_PAGES = 10; // at most, before live lines carry on
const QUEUE_MAX = 5000; // live lines held while the stored rows load
const SKEW = 5000; // ms a catch-up reads before the newest line held, for servers' clocks
const FOLLOW_UP = 5000; // ms before a catch-up runs again, while ClickHouse lags
const FOLLOW_UPS = 6;
const DRAW_EVERY = 200; // ms between draws of live lines, so a busy container can't hold the page
const SPAN = 30 * 86_400; // seconds of stored rows asked for; the server shortens it to what it keeps
const WAITING_AFTER = 10_000; // ms without anything from the agents
const NEAR_BOTTOM = 4; // px from the end that still counts as the end
const NEAR_TOP = 48; // px from the start that loads older rows

type State = "rejected" | "connecting" | "live" | "waiting" | "unavailable";

const STATUS: Record<State, string> = {
  rejected: "Stopped: reload the page to keep reading",
  connecting: "Connecting…",
  live: "Live",
  waiting: "Waiting for new lines",
  unavailable: "Not streaming"
};

const TONE: Record<State, LiveTone> = {
  rejected: "stopped",
  connecting: "quiet",
  live: "live",
  waiting: "quiet",
  unavailable: "stopped"
};

const STREAMS: [string, Filter["stream"]][] = [
  ["Both", "both"],
  ["stdout", "out"],
  ["stderr", "err"]
];

const LEVELS: [string, Filter["level"]][] = [
  ["All", "all"],
  ["Errors", "error"],
  ["Warnings", "warn"]
];

const number = (n: number) => n.toLocaleString("en-US");

// A logs view: the newest stored rows of history's query, older ones as the
// reader scrolls up, then the lines /live streams. With history null (or
// off) it is live only. chart sits under the toolbar while history can be
// read; foot says what the lines are.
export const LogStream = (props: {
  view: LogView;
  name: string;
  history: { projectId: number; query: string } | null;
  containers?: boolean;
  explorer?: string;
  chart?: React.ReactNode;
  foot: (counts: Counts, mode: HistoryMode) => React.ReactNode;
}) => {
  // A different stream or grant starts over, and so does jumping back to
  // the newest after the window gave way at that end.
  const [generation, setGeneration] = useState(0);
  return (
    <Stream
      key={`${props.view.stream}:${props.view.grant}:${generation}`}
      {...props}
      restart={() => setGeneration((g) => g + 1)}
    />
  );
};

const Stream = ({
  view,
  name,
  history,
  containers = false,
  explorer,
  chart,
  foot,
  restart
}: {
  view: LogView;
  name: string;
  history: { projectId: number; query: string } | null;
  containers?: boolean;
  explorer?: string;
  chart?: React.ReactNode;
  foot: (counts: Counts, mode: HistoryMode) => React.ReactNode;
  restart: () => void;
}) => {
  const [ledger] = useState(() => new Ledger(view.sources, view.targets));
  const [, setVersion] = useState(0);
  const [range] = useState(() => {
    const to = Math.ceil(Date.now() / 1000) + 1;
    return { from: to - SPAN, to };
  });
  const [query, setQuery] = useState("");
  const [level, setLevel] = useState<Filter["level"]>("all");
  const [stream, setStream] = useState<Filter["stream"]>("both");
  const [hidden, setHidden] = useState<ReadonlySet<string>>(new Set());
  const [wrap, setWrap] = useState(false);
  const [follow, setFollow] = useState(true);
  const [unseen, setUnseen] = useState(0);
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set());
  const [lastActivity, setLastActivity] = useState<number | null>(null);
  const [now, setNow] = useState<number | null>(null);
  const [connectedAt, setConnectedAt] = useState<number | null>(null);
  // Whether rows older than every stored row held can be read.
  const [more, setMore] = useState(false);
  const [older, setOlder] = useState<"idle" | "loading" | "failed">("idle");
  // Live lines let go while the stored rows loaded, past QUEUE_MAX.
  const [skipped, setSkipped] = useState(0);

  const deferredQuery = useDeferredValue(query.toLowerCase());
  const filter: Filter = { query: deferredQuery, level, stream, hidden };

  const projectId = history?.projectId ?? 0;
  const mql = history?.query ?? "";
  const first = useQuery({
    ...queries.runQuery(projectId, {
      query: mql,
      from: range.from,
      to: range.to,
      limit: PAGE,
      histogram: false
    }),
    enabled: history != null,
    staleTime: Infinity,
    refetchOnWindowFocus: false
  });
  const code = historyCode(first.error);
  const mode: HistoryMode = !history
    ? "none"
    : code === "off"
      ? "off"
      : code === "unavailable"
        ? "unavailable"
        : first.error
          ? "error"
          : first.data
            ? "stored"
            : "loading";

  const scroller = useRef<HTMLDivElement>(null);
  // What the batch handler, outside render, needs of the latest render.
  const latest = useRef({ filter, follow });
  useEffect(() => {
    latest.current = { filter, follow };
  });

  // The row at the top of the view, and how far below the top it sits:
  // whatever is added or let go, it stays where it was.
  const anchor = useRef<{ id: number; offset: number } | null>(null);
  const capture = useCallback(() => {
    const el = scroller.current;
    if (!el || anchor.current) return;
    const top = el.getBoundingClientRect().top;
    const items = el.querySelectorAll<HTMLElement>("[data-row]");
    let lo = 0;
    let hi = items.length - 1;
    let found: HTMLElement | null = null;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const item = items[mid];
      if (!item) break;
      if (item.getBoundingClientRect().bottom > top) {
        found = item;
        hi = mid - 1;
      } else lo = mid + 1;
    }
    if (found)
      anchor.current = {
        id: Number(found.dataset.row),
        offset: found.getBoundingClientRect().top - top
      };
  }, []);

  // Keeps the rows to MAX_ROWS from the end the reader is away from.
  const bound = useCallback(() => {
    if (ledger.rows.length <= MAX_ROWS) return;
    if (latest.current.follow) {
      if (ledger.trimOldest()) setMore(true);
    } else ledger.trimNewest();
  }, [ledger]);

  // Live batches are drawn together, DRAW_EVERY ms apart, and only once
  // the stored rows are in: a live line is checked against them first.
  // While the stored rows load (or catch up after a reconnect) the batches
  // queue, at most QUEUE_MAX lines; past that the oldest go, and the page
  // says so.
  const ready = useRef(false);
  const queue = useRef<{
    batches: Batch[];
    lines: number;
    frame: ReturnType<typeof setTimeout> | null;
  }>({ batches: [], lines: 0, frame: null });
  const draw = useCallback(() => {
    const q = queue.current;
    q.frame = null;
    if (!ready.current) return;
    const batches = q.batches;
    q.batches = [];
    q.lines = 0;
    if (!latest.current.follow) capture();
    let visible = 0;
    let active = false;
    const cutBefore = ledger.newerCut;
    for (const batch of batches) {
      const result = ledger.apply(batch);
      active ||= result.active;
      for (const row of result.added) {
        if (matches(row, latest.current.filter)) visible++;
        if (row.notice || row.stored) continue;
        const { server, replica, label } = row.origin;
        const track = ledger.trackOf(server, replica);
        if (!(row.key >= (liveFrom.current.get(track)?.at ?? Infinity)))
          liveFrom.current.set(track, {
            at: row.key,
            server,
            replica: track === server ? undefined : replica,
            name:
              track === server || label === server
                ? server
                : `${label} (${server})`
          });
      }
    }
    bound();
    if (active) setLastActivity(Date.now());
    if (!latest.current.follow && visible) setUnseen((n) => n + visible);
    if (ledger.newerCut !== cutBefore) setUnseen(0);
    setVersion((v) => v + 1);
  }, [ledger, capture, bound]);

  // Catch-ups: the stored rows from the newest line held on, so the lines
  // between them and the live ones are never missed. One reads newest
  // first, from its end back to its start (paging with runQuery's before
  // cursor), at most CATCH_UP_PAGES pages, and stops at the first page that
  // reaches its start. One runs once the first page is in and on every
  // reconnect (live batches wait meanwhile), then again for each server
  // whose stored rows haven't reached its live lines. Nothing of a chain
  // outlives the Stream: a restart or a new source remounts it.
  const client = useQueryClient();
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  // Per track (a container when every source names its own, else a
  // server: Ledger.trackOf), the time (ms) its lines are accounted for up
  // to, with no hole: its newest line held when the last catch-up was
  // asked for, moved on only by a read that started at or before it (to
  // the newest row of the track that read returned). floorRest is the same
  // for a track with none. A read that starts past a track's floor shows
  // its rows but leaves the floor, so the stretch between is still read: a
  // follow-up reads each track from its floor to its first live line.
  const floors = useRef(new Map<string, number>());
  const floorRest = useRef(Number.NEGATIVE_INFINITY);
  // from and to are ms (to absent: now). only narrows the read to one
  // track's rows. A read that can't reach from either leaves a gap note
  // where it stopped and keeps what it read, so live lines carry on
  // ("gap"), or keeps nothing and counts the lines newer than held (the
  // newest line held, ms) as not shown ("cut"). While following, a first
  // load's note goes with the oldest rows as the window fills; Load older
  // then reads that stretch back in.
  const readSince = useCallback(
    async (
      from: number,
      to: number | undefined,
      how: { short: "gap" | "cut"; held?: number; only?: Track }
    ) => {
      if (!history) return;
      const pages: Record<string, unknown>[][] = [];
      let before: string | undefined;
      let reached = false;
      for (let i = 0; i < CATCH_UP_PAGES; i++) {
        const page = await client.fetchQuery({
          ...queries.runQuery(history.projectId, {
            query: how.only ? narrow(history.query, how.only) : history.query,
            from: Math.floor(from / 1000),
            to:
              to == null
                ? Math.ceil(Date.now() / 1000) + 60
                : Math.floor(to / 1000) + 1,
            before,
            limit: CATCH_UP,
            histogram: false
          }),
          staleTime: 0,
          gcTime: 0
        });
        if (!alive.current || ledger.newerCut > 0) return;
        // Never before from: the seconds runQuery reads by reach back further.
        pages.push(page.rows.filter((row) => keyOf(row) >= from));
        const last = page.rows.at(-1);
        if (!page.before || (last && keyOf(last) <= from)) {
          reached = true;
          break;
        }
        before = page.before;
      }
      if (reached || how.short === "gap") {
        const newest = new Map<string, number>();
        for (const rows of pages) {
          ledger.addStored(rows, false);
          for (const row of rows) {
            const track = ledger.trackOf(
              typeof row.server === "string" ? row.server : "",
              typeof row.replica === "string" ? row.replica : undefined
            );
            const key = keyOf(row);
            if (key > (newest.get(track) ?? Number.NEGATIVE_INFINITY))
              newest.set(track, key);
          }
        }
        // From from on, every row is shown or the note below names the
        // stretch: that moves on the tracks whose floor from reaches.
        for (const [track, key] of newest) {
          const floor = floors.current.get(track) ?? floorRest.current;
          if (from <= floor && key > floor) floors.current.set(track, key);
        }
      }
      if (reached) return;
      if (how.short === "gap") {
        const oldest = pages.flat().at(-1);
        const at = oldest ? keyOf(oldest) : (to ?? Date.now());
        ledger.gap(
          at,
          `Lines from ${utcClock(from)} to ${utcClock(at)}${how.only ? ` on ${how.only.name}` : ""} weren't read: more were logged than a catch-up reads. Open in explorer for them.`,
          how.only?.server,
          how.only?.replica
        );
        return;
      }
      const held = how.held ?? from;
      ledger.cutNewer(
        pages.reduce(
          (n, rows) => n + rows.filter((row) => keyOf(row) > held).length,
          0
        )
      );
    },
    [client, history, ledger]
  );

  // The oldest live line drawn of each track since the stream last
  // connected (at, ms): a track's stored rows are caught up once they
  // reach it.
  const liveFrom = useRef(new Map<string, Track & { at: number }>());
  const followUp = useRef<ReturnType<typeof setTimeout> | null>(null);
  const busy = useRef(false);
  // A catch-up asked for while another runs: its marks, taken when it was
  // asked for, so a reconnect's backlog can't move them on.
  const pending = useRef<{
    marks: Map<string, number>;
    first: boolean;
    rest: number;
  } | null>(null);

  const run = useCallback(async () => {
    busy.current = true;
    while (pending.current) {
      const { marks, first, rest } = pending.current;
      pending.current = null;
      floors.current = new Map(marks);
      const values = [...marks.values()];
      if (!values.length) {
        floorRest.current = rest;
        continue;
      }
      const newest = Math.max(...values);
      // Both read back SKEW before the newest line held: a server's rows
      // land up to seconds after another's of the same time, and its clock
      // may run behind. A first load never reads before the first page's
      // oldest row (rest), and the rows it reads again are dropped by id.
      // What a reconnect can't reach it counts.
      const from = first ? Math.max(newest - SKEW, rest) : newest - SKEW;
      floorRest.current = first ? rest : from;
      try {
        await readSince(from, undefined, {
          short: first ? "gap" : "cut",
          held: newest
        });
      } catch {
        // ClickHouse didn't answer: the live lines carry on from here.
      }
      if (!alive.current) return;
    }
    busy.current = false;
    ready.current = true;
    draw();
    checkRef.current(0);
  }, [readSince, draw]);

  // Asks for a catch-up from marks (each track's newest line held, ms);
  // rest stands for a track with none. Live batches wait until it's done.
  const sync = useCallback(
    (marks: Map<string, number>, first: boolean, rest: number) => {
      const was = pending.current;
      if (was) {
        for (const [track, mark] of marks)
          was.marks.set(track, Math.min(was.marks.get(track) ?? mark, mark));
        was.first &&= first;
        was.rest = Math.min(was.rest, rest);
      } else pending.current = { marks: new Map(marks), first, rest };
      ready.current = false;
      if (!busy.current) void run();
    },
    [run]
  );

  // While some track's stored rows haven't reached its first live line,
  // reads that track's stretch, FOLLOW_UP ms apart, at most FOLLOW_UPS
  // times. A track whose floor has reached its first live line is caught
  // up. After the last try, a note says what still wasn't read.
  const check = (tries: number) => {
    if (followUp.current) clearTimeout(followUp.current);
    followUp.current = null;
    if (!alive.current || !history || ledger.newerCut > 0) return;
    const lagging: { key: string; only: Track; from: number; to: number }[] =
      [];
    for (const [key, first] of liveFrom.current) {
      let from = floors.current.get(key) ?? floorRest.current;
      if (!Number.isFinite(from)) {
        // Nothing was held of it: its lines count from just before its
        // first live one.
        from = first.at - FOLLOW_UP * 2;
        floors.current.set(key, from);
      }
      if (from >= first.at) continue;
      lagging.push({ key, only: first, from, to: first.at });
    }
    if (!lagging.length) return;
    if (tries >= FOLLOW_UPS) {
      if (!latest.current.follow) capture();
      for (const { key, only, from, to } of lagging) {
        ledger.gap(
          to,
          `Lines from ${utcClock(from)} to ${utcClock(to)} on ${only.name} weren't read: ClickHouse hadn't stored them yet. Open in explorer for them.`,
          only.server,
          only.replica
        );
        // Said, so not asked for again.
        floors.current.set(key, to);
      }
      bound();
      setVersion((v) => v + 1);
      return;
    }
    followUp.current = setTimeout(() => {
      followUp.current = null;
      if (!alive.current || busy.current) return;
      busy.current = true;
      void (async () => {
        if (!latest.current.follow) capture();
        for (const { only, from, to } of lagging) {
          try {
            await readSince(from, to, { short: "gap", only });
          } catch {
            // Tried again below, while tries last.
          }
          if (!alive.current) return;
          if (pending.current || ledger.newerCut > 0) break;
        }
        busy.current = false;
        if (pending.current) {
          void run();
          return;
        }
        bound();
        setVersion((v) => v + 1);
        checkRef.current(tries + 1);
      })();
    }, FOLLOW_UP);
  };
  const checkRef = useRef(check);
  useEffect(() => {
    checkRef.current = check;
  });
  useEffect(
    () => () => {
      if (followUp.current) clearTimeout(followUp.current);
    },
    []
  );

  // The first page in, once; or no stored rows to wait for.
  const settled = useRef(false);
  const caughtUp = useRef(false);
  useEffect(() => {
    if (settled.current) return;
    if (mode === "loading") return;
    settled.current = true;
    if (mode === "stored" && first.data) {
      ledger.addStored(first.data.rows, false);
      setMore(first.data.before != null);
      caughtUp.current = true;
      const oldest = ledger.rows.find((row) => !row.notice)?.key;
      sync(new Map(ledger.newestBy), true, oldest ?? Number.NEGATIVE_INFINITY);
      return;
    }
    ready.current = true;
    draw();
  }, [mode, first.data, ledger, draw, sync]);

  const status = useLive(
    { stream: view.stream, grant: view.grant },
    (data) => {
      const batch = data as Batch;
      if (!ledger.has(batch.source)) return;
      const q = queue.current;
      q.batches.push(batch);
      q.lines += batch.lines?.length ?? 0;
      if (!ready.current) {
        let lost = 0;
        while (q.lines > QUEUE_MAX && q.batches.length > 1) {
          const gone = q.batches.shift();
          const n = gone?.lines?.length ?? 0;
          q.lines -= n;
          lost += n;
        }
        if (lost) setSkipped((n) => n + lost);
        return;
      }
      if (q.batches.length > 500) {
        if (q.frame != null) clearTimeout(q.frame);
        draw();
      } else {
        q.frame ??= setTimeout(draw, DRAW_EVERY);
      }
    },
    (changed) => {
      if (changed !== "connected") return;
      setConnectedAt(Date.now());
      // A reconnect: the server sends a short backlog only, so read what
      // ClickHouse has from the newest line held on first. The marks are
      // taken now, before the backlog moves them. A track whose stored
      // rows hadn't reached its live lines keeps its floor as its mark, so
      // the stretch it still owes is read after this.
      if (caughtUp.current) {
        const marks = new Map(ledger.newestBy);
        const newest = Math.max(...marks.values());
        for (const [track, mark] of marks) {
          const floor = floors.current.get(track) ?? floorRest.current;
          const live = liveFrom.current.get(track)?.at;
          if (live != null && floor >= live) continue;
          if (Number.isFinite(floor)) marks.set(track, Math.min(mark, floor));
        }
        liveFrom.current.clear();
        sync(marks, false, newest - SKEW);
      } else liveFrom.current.clear();
    }
  );

  useEffect(
    () => () => {
      if (queue.current.frame != null) clearTimeout(queue.current.frame);
    },
    []
  );

  // Ticks each second so "live" turns "waiting" when the agents go quiet.
  useEffect(() => {
    const tick = () => setNow(Date.now());
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, []);

  // Older rows go in above; if that takes the rows past MAX_ROWS, the
  // newest give way, and the page says how many.
  const loadOlder = useCallback(async () => {
    const bound = ledger.olderBound();
    if (!history || !bound) return;
    setOlder("loading");
    try {
      const read = (before: string | undefined) =>
        client.fetchQuery({
          ...queries.runQuery(history.projectId, {
            query: history.query,
            from: range.from,
            // The oldest line's time, not the window's end: the lines held
            // run past the window the page opened with.
            to: bound.to,
            before,
            limit: PAGE,
            histogram: false
          }),
          staleTime: Infinity
        });
      let page = await read(bound.before);
      if (!alive.current) return;
      capture();
      let added = ledger.addStored(page.rows, true);
      // A page all of rows held already (live twins of a burst in the
      // oldest line's second) adds nothing: page on past it with its
      // cursor, strictly older each time, so paging back never sticks
      // there. Held rows fill at most MAX_ROWS / PAGE pages.
      for (let i = 0; !added && page.before && i <= MAX_ROWS / PAGE; i++) {
        page = await read(page.before);
        if (!alive.current) return;
        added = ledger.addStored(page.rows, true);
      }
      if (ledger.rows.length > MAX_ROWS) {
        latest.current.follow = false;
        setFollow(false);
        ledger.trimNewest();
        setUnseen(0);
      }
      setMore(page.before != null);
      setOlder("idle");
      setVersion((v) => v + 1);
    } catch {
      setOlder("failed");
    }
  }, [client, history, ledger, range, capture]);

  const toBottom = useCallback(() => {
    const el = scroller.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  useLayoutEffect(() => {
    const el = scroller.current;
    const at = anchor.current;
    anchor.current = null;
    if (el && at) {
      const item = el.querySelector<HTMLElement>(`[data-row="${at.id}"]`);
      if (item)
        el.scrollTop +=
          item.getBoundingClientRect().top -
          el.getBoundingClientRect().top -
          at.offset;
    } else if (follow) {
      toBottom();
    }
  });

  // Back to the newest: after the window gave way there, that is a fresh
  // start (the newest stored rows, a catch-up, then live).
  const changeFollow = (following: boolean) => {
    if (following && ledger.newerCut > 0) {
      restart();
      return;
    }
    setFollow(following);
    if (following) setUnseen(0);
  };

  const scrolled = () => {
    const el = scroller.current;
    if (!el) return;
    const atEnd =
      el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM;
    // At the end of a window cut at its newest end, only the button or
    // Follow starts over.
    if (atEnd !== follow && !(atEnd && ledger.newerCut > 0))
      changeFollow(atEnd);
    if (el.scrollTop < NEAR_TOP && more && older === "idle") void loadOlder();
  };

  const toggle = useCallback((id: number) => {
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });
    if (latest.current.follow) setFollow(false);
  }, []);

  const origins = [...ledger.origins.values()];
  const multi = origins.length > 1;
  const rows = ledger.rows;
  const counts = { all: 0, error: 0, warn: 0 };
  let stored = 0;
  for (const row of rows) {
    if (row.notice) continue;
    counts.all++;
    if (row.level === "error") counts.error++;
    if (row.level === "warn") counts.warn++;
    if (row.stored) stored++;
  }
  const shown = rows.filter((row) => matches(row, filter));
  const storedShown = shown.filter((row) => row.stored).length;
  const hits = deferredQuery
    ? shown.filter((row) => row.lower.includes(deferredQuery)).length
    : 0;
  const firstLive =
    mode === "stored" && stored > 0
      ? shown.find((row) => !row.stored && !row.notice)
      : undefined;

  const heard = Math.max(lastActivity ?? 0, connectedAt ?? 0);
  const state: State =
    status === "rejected"
      ? "rejected"
      : status !== "connected"
        ? "connecting"
        : ledger.unavailable()
          ? "unavailable"
          : now != null && now - heard > WAITING_AFTER
            ? "waiting"
            : "live";

  const keeps = mode === "stored" || mode === "loading";
  const shownNote = [
    `${number(shown.length)} lines shown`,
    keeps &&
      `${number(storedShown)} stored, ${number(shown.length - storedShown)} live`,
    deferredQuery && `${number(hits)} match “${query.trim()}”`
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <div className="relative max-w-75 min-w-44 flex-[1_1_220px]">
          <Icon
            name="search"
            className="pointer-events-none absolute start-2.5 top-1.75 size-3.5 text-ink-muted"
          />
          <input
            type="search"
            name="log_filter"
            placeholder="Filter lines"
            autoComplete="off"
            className="h-7 w-full ps-8 font-mono text-xs"
            aria-label="Search logs"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
        </div>
        {/* biome-ignore lint/a11y/useSemanticElements: a group of toggle buttons outside any form, so not a fieldset */}
        <div className="inline-flex gap-1.5" role="group" aria-label="Level">
          {LEVELS.map(([label, value]) => (
            <button
              key={value}
              type="button"
              className={chipClass}
              aria-pressed={level === value}
              onClick={() => setLevel(value)}
            >
              {label}{" "}
              <b className="font-semibold text-ink">{number(counts[value])}</b>
            </button>
          ))}
        </div>
        <Segmented role="group" aria-label="Stream">
          {STREAMS.map(([label, value]) => (
            <button
              key={value}
              type="button"
              className={segmentClass()}
              aria-pressed={stream === value}
              onClick={() => setStream(value)}
            >
              {label}
            </button>
          ))}
        </Segmented>
        {history && (
          <span
            className={tagClass}
            data-tooltip={
              keeps
                ? `The newest ${PAGE} stored lines, then lines as they arrive`
                : "Lines as they arrive; nothing is stored"
            }
          >
            <Icon name="activity" />
            {keeps ? "Stored history, then live" : "Live only"}
          </span>
        )}
        <span className="ms-auto inline-flex flex-wrap items-center gap-1.5">
          {explorer && keeps && <ExplorerLink href={explorer} />}
          <button
            type="button"
            className={chipClass}
            aria-pressed={wrap}
            onClick={() => setWrap((w) => !w)}
          >
            Wrap
          </button>
          <button
            type="button"
            className={chipClass}
            aria-pressed={follow}
            onClick={() => changeFollow(!follow)}
          >
            <Icon name="download" />
            Follow
          </button>
          <LivePill tone={TONE[state]}>{STATUS[state]}</LivePill>
        </span>
      </div>

      {mode === "off" && <LiveOnlyNote />}
      {skipped > 0 && (
        <p className="text-xs text-ink-muted">
          {number(skipped)} live line{skipped === 1 ? "" : "s"} came in while
          the stored lines loaded and {skipped === 1 ? "wasn't" : "weren't"}{" "}
          kept.
          {keeps
            ? " The catch-up from ClickHouse covers what it has stored."
            : ""}
        </p>
      )}
      {history && mode !== "off" && chart}

      <div className="flex flex-col gap-2.5">
        {containers && (
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs font-medium text-ink-muted">
              Containers
            </span>
            {origins.map((origin) => {
              const own = origin.title.endsWith(` on ${origin.server}`)
                ? origin.title.slice(0, -` on ${origin.server}`.length)
                : null;
              return (
                <button
                  key={origin.key}
                  type="button"
                  className={chipClass}
                  aria-pressed={!hidden.has(origin.key)}
                  data-logs=""
                  data-tooltip={origin.title}
                  onClick={() =>
                    setHidden((off) => {
                      const next = new Set(off);
                      if (!next.delete(origin.key)) next.add(origin.key);
                      return next;
                    })
                  }
                >
                  <span
                    className="rounded-sm bg-(--tone)/14 px-1.25 font-mono text-xs text-(--tone)"
                    data-tone={origin.tone}
                  >
                    {origin.label}
                  </span>
                  {own ? (
                    <>
                      <span className="font-mono text-xs">{own}</span>
                      <span className="text-ink-faint">on {origin.server}</span>
                    </>
                  ) : (
                    <span className="text-ink-faint">stored lines only</span>
                  )}
                </button>
              );
            })}
            <span className="ms-auto text-xs text-ink-muted">{shownNote}</span>
          </div>
        )}

        <div
          className="group relative"
          data-logs=""
          data-wrap={wrap ? "" : undefined}
        >
          <div
            className="h-[62svh] min-h-80 overflow-auto overscroll-contain rounded-tile border border-line bg-surface py-2 font-mono text-xs/5"
            role="log"
            aria-label={`${name} logs`}
            aria-live="off"
            // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling log must take focus so the keyboard can scroll it
            tabIndex={0}
            ref={scroller}
            onScroll={scrolled}
          >
            {mode === "loading" && <Spinner />}
            {mode === "stored" && (
              <div className="mb-1 flex flex-wrap items-center justify-center gap-2.5 border-b border-dashed border-line px-3.5 pt-0.5 pb-2 font-sans">
                {more ? (
                  <Button
                    type="button"
                    variant="plain"
                    size="small"
                    disabled={older === "loading"}
                    onClick={() => void loadOlder()}
                  >
                    <Icon
                      name={older === "loading" ? "spinner" : "upload"}
                      className={cx(
                        older === "loading" && "motion-safe:animate-spin"
                      )}
                    />
                    {older === "failed" ? "Try again" : "Load older"}
                  </Button>
                ) : null}
                <span className="text-xs text-ink-muted">
                  {older === "failed"
                    ? "Meridian couldn't load older lines."
                    : more
                      ? ledger.olderCut > 0
                        ? `Scrolling up loads older lines · the page holds ${number(MAX_ROWS)} lines, so older ones were let go and load again from ClickHouse`
                        : `Scrolling up loads older lines · the newest ${PAGE} stored lines come from ClickHouse`
                      : stored > 0
                        ? "The oldest stored line ClickHouse keeps for this query is above."
                        : "ClickHouse keeps no lines for this query yet."}
                </span>
              </div>
            )}
            <div className="w-max min-w-full group-data-wrap:w-auto">
              {shown.map((row) => (
                <div key={row.id} data-row={row.id}>
                  {row === firstLive && (
                    <div className="flex items-center gap-2.5 px-3.5 py-1.5 font-sans font-medium text-ok">
                      <span className="h-px flex-1 bg-ok-line" />
                      <span
                        className="size-2 rounded-full bg-ok"
                        aria-hidden="true"
                      />
                      Live from {utcClock(row.key).slice(0, 8)}
                      <span className="h-px flex-1 bg-ok-line" />
                    </div>
                  )}
                  <LogLine
                    row={row}
                    query={deferredQuery}
                    multi={multi}
                    open={open.has(row.id)}
                    onToggle={toggle}
                  />
                </div>
              ))}
            </div>
            {mode !== "loading" && shown.length === 0 && (
              <p className="p-6 text-center font-sans text-sm text-ink-muted">
                {rows.length
                  ? "No lines match."
                  : "No lines yet. New output from the container appears here."}
              </p>
            )}
          </div>
          <Appear
            show={!(ledger.newerCut === 0 && (follow || unseen === 0))}
            className="absolute inset-x-0 bottom-3 mx-auto w-fit rounded-md shadow-lg"
          >
            <Button
              type="button"
              size="small"
              onClick={() => changeFollow(true)}
            >
              <Icon name="download" />
              {ledger.newerCut > 0
                ? `${number(ledger.newerCut)}${ledger.newerMore ? "+" : ""} newer line${ledger.newerCut === 1 && !ledger.newerMore ? "" : "s"} not shown · Jump to newest`
                : `${number(unseen)} new line${unseen === 1 ? "" : "s"} · Jump to latest`}
            </Button>
          </Appear>
        </div>
        <span className="text-xs text-ink-muted">
          {foot(
            {
              shown: shown.length,
              total: counts.all,
              stored,
              live: counts.all - stored
            },
            mode
          )}
        </span>
      </div>
    </div>
  );
};

// A stored row's time (ms), or 0 when it has none.
const keyOf = (row: Record<string, unknown>): number => {
  return stamp(typeof row.ts === "string" ? row.ts : "")?.key ?? 0;
};

// What a follow-up reads alone: a server's rows, or one container's
// (replica) when the sources name theirs. name is how a note calls it.
type Track = { server: string; replica?: string; name: string };

// The query narrowed to one track's rows: logs{service=x} becomes
// logs{service=x, server="name"}, with replica="id" after it for a
// container. A query without a selector stays whole.
const narrow = (query: string, only: Track): string => {
  const at = query.lastIndexOf("}");
  if (at < 0) return query;
  const replica = only.replica ? `, replica=${quoted(only.replica)}` : "";
  return `${query.slice(0, at)}, server=${quoted(only.server)}${replica}${query.slice(at)}`;
};
