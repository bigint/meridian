import {
  type Query,
  type QueryKey,
  useQueryClient
} from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { openLive } from "@/lib/live";

type LiveStatus = "connecting" | "connected" | "disconnected" | "rejected";

// A grant lasts 12 h; a refusal sooner than this was for another reason, so asking again won't help.
const RENEW_AFTER = 60_000;

const grantOf = (data: unknown): unknown => {
  return (data as { grant?: unknown } | undefined)?.grant;
};

// Handlers may be inline: the stream reopens only when params change.
export const useLive = (
  params: Record<string, string | number> | null,
  received: (data: unknown, type: string) => void,
  changed?: (status: LiveStatus) => void
): LiveStatus => {
  const client = useQueryClient();
  const [status, setStatus] = useState<LiveStatus>("connecting");
  const handlers = useRef({ received, changed });
  useEffect(() => {
    handlers.current = { received, changed };
  });

  const key = params
    ? new URLSearchParams(
        Object.entries(params).map(([k, v]) => [k, String(v)])
      ).toString()
    : "";

  const [streaming, setStreaming] = useState(key);
  if (streaming !== key) {
    setStreaming(key);
    setStatus("connecting");
  }

  useEffect(() => {
    if (!key) return;
    let closed = false;
    const update = (next: LiveStatus) => {
      setStatus(next);
      handlers.current.changed?.(next);
    };
    const opened = Object.fromEntries(new URLSearchParams(key));
    const grant = opened.grant;
    const renew = async (): Promise<boolean> => {
      const lapsed = (query: Query) =>
        query.meta?.stream === true &&
        grant !== undefined &&
        grantOf(query.state.data) === grant &&
        Date.now() - query.state.dataUpdatedAt > RENEW_AFTER;
      const views = client
        .getQueryCache()
        .findAll({ type: "active", predicate: lapsed });
      if (views.length === 0) return false;
      await client.refetchQueries({
        type: "active",
        predicate: (query) => views.includes(query)
      });
      return views.some((query) => grantOf(query.state.data) !== grant);
    };
    const live = openLive(opened, {
      received: (data, type) => handlers.current.received(data, type),
      connected: () => update("connected"),
      disconnected: () => update("disconnected"),
      rejected: () => {
        void renew().then((renewed) => {
          if (!closed && !renewed) update("rejected");
        });
      }
    });
    return () => {
      closed = true;
      live.close();
    };
  }, [key, client]);

  return status;
};

const idsKey = (ids: readonly string[]) => [...ids].sort().join(",");

// A grant streams the containers it named, so the view is read again when they change.
export const useFollowContainers = (
  queryKey: QueryKey,
  view: { sources: readonly { id: string }[] } | undefined,
  current: readonly string[] | undefined
) => {
  const client = useQueryClient();
  const want = current && idsKey(current);
  const have = view && idsKey(view.sources.map((s) => s.id));
  // Not asked again for the same pair while in flight or when it comes back unchanged.
  const asked = useRef<string | null>(null);
  useEffect(() => {
    if (want === undefined || have === undefined || want === have) return;
    const pair = `${want}|${have}`;
    if (asked.current === pair) return;
    asked.current = pair;
    void client.invalidateQueries({ queryKey, exact: true });
  }, [client, queryKey, want, have]);
};
