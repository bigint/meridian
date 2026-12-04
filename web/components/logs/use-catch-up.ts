"use client";

import { type QueryClient, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { queries } from "@/lib/api/queries";
import { clockMs } from "@/lib/time";
import { type Ledger, type Row, stamp } from "./model";
import { quoted } from "./parts";

const CATCH_UP = 1000; // stored rows a catch-up page reads
const CATCH_UP_PAGES = 10; // at most, before live lines carry on
const SKEW = 5000; // ms a catch-up reads before the newest line held, for servers' clocks
const FOLLOW_UP = 5000; // ms before a catch-up runs again, while stored rows lag
const FOLLOW_UPS = 6;

type History = { projectId: number; query: string };

// What a follow-up reads alone: a server's rows, or one container's
// (replica) when the sources name theirs. name is how a note calls it.
type Track = { server: string; replica?: string; name: string };

// What the catch-up needs of the stream that holds it, read when it is
// used, so each render may hand new ones.
type Host = {
  ledger: Ledger;
  history: History | null;
  // Whether the reader is at the newest end.
  following: () => boolean;
  // Holds the row at the top of the view where it is while rows go in.
  capture: () => void;
  // Rows went in outside a draw: trim and draw them.
  changed: () => void;
  // The catch-up is done: the live lines that waited can be drawn.
  drawn: () => void;
};

// Catch-ups: the stored rows from the newest line held on, so the lines
// between them and the live ones are never missed. One reads newest first,
// from its end back to its start (paging with runQuery's before cursor), at
// most CATCH_UP_PAGES pages, and stops at the first page that reaches its
// start. One runs once the first page is in (start) and on every reconnect
// (reconnected), while live batches wait (ready is false), then again for
// each track whose stored rows haven't reached its live lines. Nothing of a
// chain outlives the stream: a restart or a new source remounts it.
export const useCatchUp = (host: Host) => {
  const client = useQueryClient();
  const current = useRef(host);
  useEffect(() => {
    current.current = host;
  });
  const [catchUp] = useState(() => catchUpOf(client, current));
  useEffect(() => {
    catchUp.mount();
    return catchUp.unmount;
  }, [catchUp]);
  return catchUp;
};

const catchUpOf = (client: QueryClient, host: { current: Host }) => {
  let alive = true;
  // Whether live batches may be drawn: the stored rows are in and no
  // catch-up runs.
  let ready = false;
  // Whether the first page went in, so a reconnect reads on from it.
  let caughtUp = false;
  let busy = false;
  let followUp: ReturnType<typeof setTimeout> | null = null;
  // Per track (a container when every source names its own, else a
  // server: Ledger.trackOf), the time (ms) its lines are accounted for up
  // to, with no hole: its newest line held when the last catch-up was asked
  // for, moved on only by a read that started at or before it (to the
  // newest row of the track that read returned). floorRest is the same for
  // a track with none. A read that starts past a track's floor shows its
  // rows but leaves the floor, so the stretch between is still read: a
  // follow-up reads each track from its floor to its first live line.
  let floors = new Map<string, number>();
  let floorRest = Number.NEGATIVE_INFINITY;
  // The oldest live line drawn of each track since the stream last
  // connected (at, ms): a track's stored rows are caught up once they
  // reach it.
  const liveFrom = new Map<string, Track & { at: number }>();
  // A catch-up asked for while another runs: its marks, taken when it was
  // asked for, so a reconnect's backlog can't move them on.
  let pending: {
    marks: Map<string, number>;
    first: boolean;
    rest: number;
  } | null = null;

  // from and to are ms (to absent: now). only narrows the read to one
  // track's rows. A read that can't reach from either leaves a gap note
  // where it stopped and keeps what it read, so live lines carry on
  // ("gap"), or keeps nothing and counts the lines newer than held (the
  // newest line held, ms) as not shown ("cut"). While following, a first
  // load's note goes with the oldest rows as the window fills; Load older
  // then reads that stretch back in.
  const readSince = async (
    from: number,
    to: number | undefined,
    how: { short: "gap" | "cut"; held?: number; only?: Track }
  ) => {
    const { history, ledger } = host.current;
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
      if (!alive || ledger.newerCut > 0) return;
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
        const floor = floors.get(track) ?? floorRest;
        if (from <= floor && key > floor) floors.set(track, key);
      }
    }
    if (reached) return;
    if (how.short === "gap") {
      const oldest = pages.flat().at(-1);
      const at = oldest ? keyOf(oldest) : (to ?? Date.now());
      ledger.gap(
        at,
        `Lines from ${clockMs(from)} to ${clockMs(at)} UTC${how.only ? ` on ${how.only.name}` : ""} weren't read: more were logged than a catch-up reads. Open in explorer for them.`,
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
  };

  const run = async () => {
    busy = true;
    while (pending) {
      const { marks, first, rest } = pending;
      pending = null;
      floors = new Map(marks);
      const values = [...marks.values()];
      if (!values.length) {
        floorRest = rest;
        continue;
      }
      const newest = Math.max(...values);
      // Both read back SKEW before the newest line held: a server's rows
      // land up to seconds after another's of the same time, and its clock
      // may run behind. A first load never reads before the first page's
      // oldest row (rest), and the rows it reads again are dropped by id.
      // What a reconnect can't reach it counts.
      const from = first ? Math.max(newest - SKEW, rest) : newest - SKEW;
      floorRest = first ? rest : from;
      try {
        await readSince(from, undefined, {
          short: first ? "gap" : "cut",
          held: newest
        });
      } catch {
        // Stored rows couldn't be read: the live lines carry on from here.
      }
      if (!alive) return;
    }
    busy = false;
    ready = true;
    host.current.drawn();
    check(0);
  };

  // Asks for a catch-up from marks (each track's newest line held, ms);
  // rest stands for a track with none. Live batches wait until it's done.
  const sync = (marks: Map<string, number>, first: boolean, rest: number) => {
    if (pending) {
      for (const [track, mark] of marks)
        pending.marks.set(
          track,
          Math.min(pending.marks.get(track) ?? mark, mark)
        );
      pending.first &&= first;
      pending.rest = Math.min(pending.rest, rest);
    } else pending = { marks: new Map(marks), first, rest };
    ready = false;
    if (!busy) void run();
  };

  // While some track's stored rows haven't reached its first live line,
  // reads that track's stretch, FOLLOW_UP ms apart, at most FOLLOW_UPS
  // times. A track whose floor has reached its first live line is caught
  // up. After the last try, a note says what still wasn't read.
  const check = (tries: number) => {
    if (followUp) clearTimeout(followUp);
    followUp = null;
    const { history, ledger } = host.current;
    if (!alive || !history || ledger.newerCut > 0) return;
    const lagging: { key: string; only: Track; from: number; to: number }[] =
      [];
    for (const [key, first] of liveFrom) {
      let from = floors.get(key) ?? floorRest;
      if (!Number.isFinite(from)) {
        // Nothing was held of it: its lines count from just before its
        // first live one.
        from = first.at - FOLLOW_UP * 2;
        floors.set(key, from);
      }
      if (from >= first.at) continue;
      lagging.push({ key, only: first, from, to: first.at });
    }
    if (!lagging.length) return;
    if (tries >= FOLLOW_UPS) {
      if (!host.current.following()) host.current.capture();
      for (const { key, only, from, to } of lagging) {
        ledger.gap(
          to,
          `Lines from ${clockMs(from)} to ${clockMs(to)} UTC on ${only.name} weren't read: they weren't stored yet. Open in explorer for them.`,
          only.server,
          only.replica
        );
        // Said, so not asked for again.
        floors.set(key, to);
      }
      host.current.changed();
      return;
    }
    followUp = setTimeout(() => {
      followUp = null;
      if (!alive || busy) return;
      busy = true;
      void (async () => {
        if (!host.current.following()) host.current.capture();
        for (const { only, from, to } of lagging) {
          try {
            await readSince(from, to, { short: "gap", only });
          } catch {
            // Tried again below, while tries last.
          }
          if (!alive) return;
          if (pending || host.current.ledger.newerCut > 0) break;
        }
        busy = false;
        if (pending) {
          void run();
          return;
        }
        host.current.changed();
        check(tries + 1);
      })();
    }, FOLLOW_UP);
  };

  return {
    mount: () => {
      alive = true;
    },
    unmount: () => {
      alive = false;
      if (followUp) clearTimeout(followUp);
    },
    alive: () => alive,
    ready: () => ready,
    // No stored rows to wait for: live batches are drawn as they come.
    skip: () => {
      ready = true;
    },
    // The first page is in: catch up from it to the live lines. oldest is
    // its oldest row's time (ms).
    start: (oldest: number) => {
      caughtUp = true;
      sync(new Map(host.current.ledger.newestBy), true, oldest);
    },
    // A live line was drawn: the first of its track since the stream
    // connected is where that track's stored rows must reach.
    seen: (row: Row) => {
      const { ledger } = host.current;
      const { server, replica, label } = row.origin;
      const track = ledger.trackOf(server, replica);
      if (!(row.key >= (liveFrom.get(track)?.at ?? Infinity)))
        liveFrom.set(track, {
          at: row.key,
          server,
          replica: track === server ? undefined : replica,
          name:
            track === server || label === server
              ? server
              : `${label} (${server})`
        });
    },
    // A reconnect: the server sends a short backlog only, so read what is
    // stored from the newest line held on first. The marks are taken now,
    // before the backlog moves them. A track whose stored rows hadn't
    // reached its live lines keeps its floor as its mark, so the stretch it
    // still owes is read after this.
    reconnected: () => {
      if (!caughtUp) {
        liveFrom.clear();
        return;
      }
      const marks = new Map(host.current.ledger.newestBy);
      const newest = Math.max(...marks.values());
      for (const [track, mark] of marks) {
        const floor = floors.get(track) ?? floorRest;
        const live = liveFrom.get(track)?.at;
        if (live != null && floor >= live) continue;
        if (Number.isFinite(floor)) marks.set(track, Math.min(mark, floor));
      }
      liveFrom.clear();
      sync(marks, false, newest - SKEW);
    }
  };
};

// A stored row's time (ms), or 0 when it has none.
const keyOf = (row: Record<string, unknown>): number => {
  return stamp(typeof row.ts === "string" ? row.ts : "")?.key ?? 0;
};

// The query narrowed to one track's rows: logs{service=x} becomes
// logs{service=x, server="name"}, with replica="id" after it for a
// container. A query without a selector stays whole.
const narrow = (query: string, only: Track): string => {
  const at = query.lastIndexOf("}");
  if (at < 0) return query;
  const replica = only.replica ? `, replica=${quoted(only.replica)}` : "";
  return `${query.slice(0, at)}, server=${quoted(only.server)}${replica}${query.slice(at)}`;
};
