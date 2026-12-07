import { useEffect, useRef, useState } from "react";
import type { components } from "@/lib/api/schema";
import { useLive } from "@/lib/use-live";
import type { Batch } from "./book";

type LogView = components["schemas"]["LogView"];

// Where a read of older rows stands.
export type OlderState = "idle" | "loading" | "failed";

export const MAX_ROWS = 5000; // rows held; past it the oldest go
const DRAW_EVERY = 200; // ms live rows gather before they are drawn

type Page<T> = { rows: T[]; before?: string | null };

type Held<T> = {
  reset: string;
  rows: T[]; // oldest first
  before: string | null; // cursor for the next older page
  cut: boolean; // the oldest rows were let go: no more older pages
};

// useTail is a log as one list, oldest first: the newest stored page
// (first), older pages on loadOlder, and the rows of a live stream (view)
// as they come. A row whose key is held already is left out, so a live
// line and its stored copy show once. At most MAX_ROWS are held: past that
// the oldest go. Paused, live rows wait for resume. A new reset starts over.
export const useTail = <T>({
  reset,
  first,
  older,
  view,
  parse,
  keyOf,
  atOf
}: {
  reset: string;
  first: Page<T> | undefined;
  older: (before: string) => Promise<Page<T>>;
  view: LogView | null;
  parse: (batch: Batch) => T[];
  keyOf: (row: T) => string;
  atOf: (row: T) => number;
}) => {
  const empty = (): Held<T> => ({ reset, rows: [], before: null, cut: false });
  const [held, setHeld] = useState(empty);
  const [olderState, setOlderState] = useState<OlderState>("idle");
  const [paused, setPaused] = useState(false);
  const [waiting, setWaiting] = useState<T[]>([]);
  const [heard, setHeard] = useState(0);
  if (held.reset !== reset) {
    setHeld(empty());
    setOlderState("idle");
    setWaiting([]);
  }

  const add = (h: Held<T>, incoming: T[]): Held<T> => {
    const keys = new Set(h.rows.map(keyOf));
    const fresh = incoming.filter((row) => {
      const key = keyOf(row);
      if (keys.has(key)) return false;
      keys.add(key);
      return true;
    });
    if (!fresh.length) return h;
    const rows = [...h.rows, ...fresh].sort((a, b) => atOf(a) - atOf(b));
    if (rows.length <= MAX_ROWS) return { ...h, rows };
    return { ...h, rows: rows.slice(-MAX_ROWS), cut: true };
  };

  // The latest render's values, for the stream's handler and reads that
  // finish later.
  const now = useRef({ reset, held, paused, add, older });
  useEffect(() => {
    now.current = { reset, held, paused, add, older };
  });

  useEffect(() => {
    if (!first) return;
    setHeld((h) =>
      h.reset === reset
        ? { ...now.current.add(h, first.rows), before: first.before ?? null }
        : h
    );
  }, [first, reset]);

  const loadOlder = async () => {
    const { reset: asked, held: h } = now.current;
    if (!h.before || h.cut || olderState === "loading") return;
    setOlderState("loading");
    try {
      const page = await now.current.older(h.before);
      if (now.current.reset !== asked) return;
      setHeld((x) => ({
        ...now.current.add(x, page.rows),
        before: page.before ?? null
      }));
      setOlderState("idle");
    } catch {
      if (now.current.reset === asked) setOlderState("failed");
    }
  };

  // Live rows gather in buffer and go in together, DRAW_EVERY ms apart.
  const buffer = useRef<{
    rows: T[];
    timer: ReturnType<typeof setTimeout> | null;
  }>({ rows: [], timer: null });
  const flush = () => {
    const b = buffer.current;
    b.timer = null;
    const rows = b.rows;
    b.rows = [];
    setHeard(Date.now());
    if (!rows.length) return;
    if (now.current.paused) setWaiting((w) => [...w, ...rows].slice(-MAX_ROWS));
    else setHeld((h) => now.current.add(h, rows));
  };
  useEffect(() => {
    const b = buffer.current;
    return () => {
      if (b.timer) clearTimeout(b.timer);
    };
  }, []);

  const status = useLive(
    view && { stream: view.stream, grant: view.grant },
    (data) => {
      const b = buffer.current;
      b.rows.push(...parse(data as Batch));
      b.timer ??= setTimeout(flush, DRAW_EVERY);
    },
    (changed) => {
      if (changed === "connected") setHeard(Date.now());
    }
  );

  const pause = () => setPaused(true);
  const resume = () => {
    setPaused(false);
    setHeld((h) => now.current.add(h, waiting));
    setWaiting([]);
  };

  return {
    rows: held.rows,
    // Older stored rows can be read.
    more: held.before != null && !held.cut,
    cut: held.cut,
    olderState,
    loadOlder,
    status,
    // When the stream was last heard from (ms): a batch, or connecting.
    heard,
    paused,
    pause,
    resume,
    waiting: waiting.length
  };
};
