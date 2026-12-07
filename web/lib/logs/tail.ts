import { useEffect, useRef, useState } from "react";
import type { components } from "@/lib/api/schema";
import { useLive } from "@/lib/use-live";
import type { Batch } from "./book";

type Live = Pick<components["schemas"]["LogView"], "stream" | "grant">;

export type OlderState = "idle" | "loading" | "failed";

export const MAX_ROWS = 5000;
const DRAW_EVERY = 200;

type Page<T> = { rows: T[]; before?: string | null };

type Held<T> = {
  reset: string;
  rows: T[];
  before: string | null;
  cut: boolean;
};

// A row whose key is held is skipped, so a live line and its stored copy show once.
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
  view: Live | null;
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
    more: held.before != null && !held.cut,
    cut: held.cut,
    olderState,
    loadOlder,
    status,
    heard,
    paused,
    pause,
    resume,
    waiting: waiting.length
  };
};
