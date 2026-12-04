"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { RANGE_MS, type Range } from "@/components/charts/format";
import { queries } from "@/lib/api/queries";
import type { Batch, LiveStatus, LogView } from "./live-feed";
import {
  type Incoming,
  KEEP,
  mergeRequests,
  parseRequest,
  type Request,
  storedRequest
} from "./requests";
import type { Warning } from "./series";

// Stored rows a page.
const PAGE = 100;

// Where the next stored page starts: older than a cursor, or before a time
// (Unix seconds). null once the pages reach the range's start.
type Next = { before?: string; to: number } | null;

// What reading stored requests last said.
export type Stored = {
  next: Next;
  loading: boolean;
  // The first page has been asked for.
  started: boolean;
  error: unknown;
  warnings: Warning[];
};

// Where stored pages go on from once the oldest rows were let go: older
// than the oldest stored row still held, else before the oldest row.
const resumeFrom = (rows: Request[]): Next => {
  for (let i = rows.length - 1; i >= 0; i--) {
    const cursor = rows[i]?.cursor;
    if (cursor)
      return { before: cursor, to: Math.ceil((rows[i]?.at ?? 0) / 1000) + 1 };
  }
  const oldest = rows.at(-1);
  return oldest ? { to: Math.ceil(oldest.at / 1000) } : null;
};

// useRequests is the requests list and how it fills: the proxy's live lines
// at the top as they come (held back while paused), the stored ones paged in
// below, back to the range's start. Narrowed to a service, only its rows
// count toward the rows the list keeps.
export const useRequests = ({
  view,
  serviceId,
  range
}: {
  view: LogView | undefined;
  serviceId: number | null;
  range: Range;
}) => {
  const client = useQueryClient();
  const [rows, setRows] = useState<Request[]>([]);
  const [dropped, setDropped] = useState(0);
  const [live, setLive] = useState<LiveStatus>("connecting");
  const [paused, setPaused] = useState<number | null>(null);
  const [off, setOff] = useState<ReadonlySet<string>>(new Set());
  const [stored, setStored] = useState<Stored>({
    next: null,
    loading: false,
    started: false,
    error: null,
    warnings: []
  });
  // The range's start, fixed when the view opens.
  const [from] = useState(
    () => Math.floor(Date.now() / 1000) - RANGE_MS[range] / 1000
  );
  // Lines already taken (a stream can repeat itself), the next row id, the
  // rows now (for the handlers), and what waits while paused.
  const seen = useRef(new Set<string>());
  const ids = useRef({ next: 1 });
  const current = useRef<Request[]>([]);
  const held = useRef<Incoming[]>([]);
  const pausedRef = useRef(false);
  // Where the next stored page starts, and whether one is on its way, for
  // the handlers; stored mirrors them for the view.
  const nextRef = useRef<Next | undefined>(undefined);
  const busy = useRef(false);
  const setNext = useCallback((next: Next | undefined) => {
    nextRef.current = next;
    setStored((s) => ({
      ...s,
      next: next ?? null,
      started: next !== undefined
    }));
  }, []);

  // Takes new rows into the list. When the oldest go to keep it at KEEP,
  // the next stored page starts again from the oldest row still held.
  const take = useCallback(
    (incoming: Incoming[]) => {
      const merged = mergeRequests(
        current.current,
        incoming,
        ids.current,
        (r) => serviceId == null || r.serviceId === serviceId
      );
      current.current = merged.rows;
      setRows(merged.rows);
      if (merged.dropped > 0) {
        setDropped((n) => n + merged.dropped);
        if (nextRef.current !== undefined) setNext(resumeFrom(merged.rows));
      }
    },
    [serviceId, setNext]
  );

  const onBatch = useCallback(
    (batch: Batch) => {
      const source = view?.sources.find((s) => s.id === batch.source);
      if (!source) return;
      if (batch.off || batch.refused) {
        setOff((s) => new Set(s).add(source.server));
      }
      const incoming: Incoming[] = [];
      for (const line of batch.lines ?? []) {
        const key = `${batch.source}\n${line.t}\n${line.m}`;
        if (seen.current.has(key)) continue;
        seen.current.add(key);
        if (seen.current.size > KEEP * 2) {
          const oldest = seen.current.values().next().value;
          if (oldest !== undefined) seen.current.delete(oldest);
        }
        const r = parseRequest(line, source.server);
        // A forward's service is the other node's; keep it to pair it.
        if (
          r &&
          (serviceId == null || r.forwarded || r.serviceId === serviceId)
        )
          incoming.push(r);
      }
      if (incoming.length === 0) return;
      if (pausedRef.current) {
        // The list keeps KEEP rows, so no more than that wait for Resume,
        // however long the pause: the oldest go.
        held.current.push(...incoming);
        if (held.current.length > KEEP)
          held.current.splice(0, held.current.length - KEEP);
      } else take(incoming);
    },
    [view, serviceId, take]
  );

  // Reads the next stored page and takes its rows. The first ends at the
  // oldest live row, or now; the rest go on from the oldest stored row.
  const loadOlder = useCallback(async () => {
    if (busy.current) return;
    let next = nextRef.current;
    if (next === undefined) {
      const oldest = current.current.at(-1);
      next = {
        to: oldest ? Math.ceil(oldest.at / 1000) : Math.floor(Date.now() / 1000)
      };
    }
    if (!next) return;
    busy.current = true;
    setStored((s) => ({ ...s, started: true, loading: true, error: null }));
    try {
      const result = await client.fetchQuery({
        ...queries.runQuery(null, {
          source: "http",
          service: serviceId ?? undefined,
          from,
          to: Math.min(next.to, Math.floor(Date.now() / 1000)),
          before: next.before,
          limit: PAGE,
          histogram: false
        }),
        // A page is read once and never again under its key: it isn't kept.
        staleTime: 0,
        gcTime: 0
      });
      take(result.rows.map(storedRequest));
      setNext(result.before ? { before: result.before, to: next.to } : null);
      setStored((s) => ({
        ...s,
        loading: false,
        warnings: [
          ...s.warnings,
          ...result.warnings.filter(
            (w) => !s.warnings.some((had) => had.message === w.message)
          )
        ]
      }));
    } catch (error) {
      // Trying again asks for the same page.
      setStored((s) => ({
        ...s,
        loading: false,
        started: nextRef.current !== undefined,
        error
      }));
    } finally {
      busy.current = false;
    }
  }, [client, from, serviceId, take, setNext]);

  // The first stored page loads with the view.
  const first = useRef(false);
  useEffect(() => {
    if (first.current) return;
    first.current = true;
    void loadOlder();
  }, [loadOlder]);

  const pause = useCallback(() => {
    pausedRef.current = true;
    setPaused(Date.now());
  }, []);
  const resume = useCallback(() => {
    pausedRef.current = false;
    const waiting = held.current;
    held.current = [];
    setPaused(null);
    if (waiting.length) take(waiting);
  }, [take]);

  return {
    rows,
    dropped,
    live,
    setLive,
    paused,
    pause,
    resume,
    off,
    stored,
    onBatch,
    loadOlder
  };
};
