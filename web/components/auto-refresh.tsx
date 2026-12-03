"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { openLive } from "@/lib/live";

// The least time between two refreshes, and the fallback that catches what
// no event announces, such as an agent going silent.
const GAP = 3_000;
const FALLBACK = 30_000;

// Asks the API again for what the page shows when the hub says something
// changed (a snapshot, a sync, a deploy's run). Only the reads on screen go
// out, and never a log view's or a history read's (see queries). What is
// typed in forms stays.
// A hidden tab waits until it is shown again.
export const AutoRefresh = () => {
  const client = useQueryClient();
  useEffect(() => {
    let last = Date.now();
    let pending = false;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const refresh = () => {
      if (document.hidden) {
        pending = true;
        return;
      }
      const wait = last + GAP - Date.now();
      if (wait > 0) {
        timer ??= setTimeout(() => {
          timer = null;
          refresh();
        }, wait);
        return;
      }
      pending = false;
      last = Date.now();
      void client.invalidateQueries({
        type: "active",
        predicate: (query) => !query.meta?.stream && !query.meta?.history
      });
    };
    const shown = () => {
      if (!document.hidden && pending) refresh();
    };

    const live = openLive({ stream: "refresh" }, { received: refresh });
    const fallback = setInterval(() => {
      if (Date.now() - last >= FALLBACK) refresh();
    }, FALLBACK);
    document.addEventListener("visibilitychange", shown);
    return () => {
      live.close();
      clearInterval(fallback);
      if (timer) clearTimeout(timer);
      document.removeEventListener("visibilitychange", shown);
    };
  }, [client]);
  return null;
};
