import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { openLive } from "@/lib/live";

// Also the fallback for changes no event announces, like an agent going silent.
const GAP = 3_000;
const FALLBACK = 30_000;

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
