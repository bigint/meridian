"use client";

import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useSyncExternalStore } from "react";
import { openLive } from "@/lib/live";

// The least time between two refreshes, and the fallback that catches what
// no event announces, such as an agent going silent.
const GAP = 3_000;
const FALLBACK = 30_000;

// Whether the refresh stream the page's data rides on is connected, for the
// top bar's Live pill. A page with no AutoRefresh has no stream: not live.
// Each mounted AutoRefresh reports its own stream: the pill is on while any
// one is connected. Navigating between two pages swaps one instance for the
// next, so an unmount alone leaves the pill as it was; it goes off only when
// the last instance is gone or a stream really drops.
let connected = false;
let mounted = 0;
const up = new Set<symbol>();
const listeners = new Set<() => void>();
function publish() {
  const next = mounted > 0 && up.size > 0;
  if (connected === next) return;
  connected = next;
  for (const listener of listeners) listener();
}
function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useRefreshConnected(): boolean {
  return useSyncExternalStore(
    subscribe,
    () => connected,
    () => false
  );
}

// Asks the API again for what the page shows when the hub says something
// changed (a snapshot, a sync, a deploy's run). Only the reads on screen go
// out, and never a log view's or a history read's (see queries). What is
// typed in forms stays.
// A hidden tab waits until it is shown again.
export function AutoRefresh() {
  const client = useQueryClient();
  useEffect(() => {
    const id = Symbol("refresh");
    mounted++;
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

    const live = openLive(
      { stream: "refresh" },
      {
        received: refresh,
        connected: () => {
          up.add(id);
          publish();
        },
        disconnected: () => {
          up.delete(id);
          publish();
        },
        rejected: () => {
          up.delete(id);
          publish();
        }
      }
    );
    const fallback = setInterval(() => {
      if (Date.now() - last >= FALLBACK) refresh();
    }, FALLBACK);
    document.addEventListener("visibilitychange", shown);
    return () => {
      live.close();
      up.delete(id);
      mounted--;
      if (mounted === 0) publish();
      clearInterval(fallback);
      if (timer) clearTimeout(timer);
      document.removeEventListener("visibilitychange", shown);
    };
  }, [client]);
  return null;
}
