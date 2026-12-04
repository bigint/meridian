"use client";

import { useCallback, useEffect, useRef, useSyncExternalStore } from "react";
import type { Source } from "./filters";

// Whether the tab is hidden: live waits while it is.
const onVisibility = (changed: () => void) => {
  document.addEventListener("visibilitychange", changed);
  return () => document.removeEventListener("visibilitychange", changed);
};
export const usePageHidden = () =>
  useSyncExternalStore(
    onVisibility,
    () => document.visibilityState === "hidden",
    () => false
  );

// useLiveReads reads a following run's newer rows and its histogram again
// while on. nudge says the agents streamed a line the filters may keep.
export const useLiveReads = ({
  on,
  source,
  resultsKey,
  loadNewer,
  refreshHistogram,
  scroller
}: {
  on: boolean;
  source: Source;
  resultsKey: string;
  // held: the table is scrolled down, so new rows wait behind the pill.
  loadNewer: (held: boolean) => Promise<void>;
  refreshHistogram: () => Promise<void>;
  scroller: React.RefObject<HTMLElement | null>;
}) => {
  const nudged = useRef<number | null>(null);
  const busy = useRef(false);
  // When the run's rows and its histogram were last read.
  const reads = useRef({ key: "", rows: 0, histogram: 0 });

  useEffect(() => {
    if (!on) return;
    const t0 = Date.now();
    if (reads.current.key !== resultsKey) {
      // A new run: its first page was just read.
      reads.current = { key: resultsKey, rows: t0, histogram: t0 };
      nudged.current = null;
    }
    // Back from a hidden tab (or a pause): read at once.
    else nudged.current = t0 - 2_500;
    // Build logs have no stream: they are read every 5 s. Lines from a
    // stream wait 2.5 s for the agents to ship them to ClickHouse, then one
    // read covers them all; with no stream, the rows are read every 30 s.
    // The histogram is read again every minute, live counting the new rows
    // into it between.
    const every = source === "build_logs" ? 5_000 : 30_000;
    const timer = setInterval(async () => {
      if (busy.current) return;
      const t = Date.now();
      const r = reads.current;
      if (t - r.histogram >= 60_000) {
        busy.current = true;
        r.histogram = t;
        await refreshHistogram();
        busy.current = false;
        return;
      }
      const due =
        (nudged.current !== null && t - nudged.current >= 2_500) ||
        t - r.rows >= every;
      if (!due) return;
      busy.current = true;
      nudged.current = null;
      r.rows = t;
      await loadNewer((scroller.current?.scrollTop ?? 0) > 4);
      busy.current = false;
    }, 1_000);
    return () => clearInterval(timer);
  }, [on, source, loadNewer, refreshHistogram, resultsKey, scroller]);

  const nudge = useCallback(() => {
    nudged.current ??= Date.now();
  }, []);
  return nudge;
};
