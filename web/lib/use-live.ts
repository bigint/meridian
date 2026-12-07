import {
  type Query,
  type QueryKey,
  useQueryClient
} from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { openLive } from "@/lib/live";

// Where a /live stream stands: waiting for the server's confirm, streaming,
// dropped and retrying, or turned down with no fresh grant to be had.
type LiveStatus = "connecting" | "connected" | "disconnected" | "rejected";

// A grant lasts 12 hours. A stream turned down with a grant whose view was
// read longer ago than this asks for the view again; one turned down sooner
// than that was refused for another reason, and asking again would only
// be refused again.
const RENEW_AFTER = 60_000;

// The grant a log view (see queries) hands out.
const grantOf = (data: unknown): unknown => {
  return (data as { grant?: unknown } | undefined)?.grant;
};

// Opens a /live stream while the component is mounted, hands each message
// to received and each change of status to changed. The stream reopens only
// when params change, not when the handlers do, so they may be inline
// functions. With params null, no stream is opened.
// A stream turned down whose grant has had time to lapse reads its view
// again: a session still signed in gets a fresh grant, and the page's
// stream starts over with it; one that ended gets 401, which goes to
// sign-in. Only when no fresh grant comes is the stream "rejected".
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

  // Another stream starts over at "connecting", not where the last one was.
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
    // The log views on screen that handed out this stream's grant long
    // enough ago for it to have lapsed: read again, each gets a new one.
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
      // While the view is read again the stream stays "disconnected"; a
      // new grant opens a new stream in its place.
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

// A set of ids as one string, the same whatever their order.
const idsKey = (ids: readonly string[]) => [...ids].sort().join(",");

// useFollowContainers keeps a log view on the containers that run now. A
// view's grant streams the containers it named when it was read, so once a
// deploy (or a node) swaps them, the view is read again and its stream
// starts over with the new grant. current is the ids the view would name if
// it were read now (serviceLogContainers or projectLogContainers, which the
// page's live refresh keeps fresh): only when they differ from the view's is
// it read again, so the toolbar and the lines on screen stay put through
// every other change.
export const useFollowContainers = (
  queryKey: QueryKey,
  view: { sources: readonly { id: string }[] } | undefined,
  current: readonly string[] | undefined
) => {
  const client = useQueryClient();
  const want = current && idsKey(current);
  const have = view && idsKey(view.sources.map((s) => s.id));
  // The last (current, view) pair it read the view again for: while that
  // read is on its way, and if it comes back no different, it isn't asked
  // for again.
  const asked = useRef<string | null>(null);
  useEffect(() => {
    if (want === undefined || have === undefined || want === have) return;
    const pair = `${want}|${have}`;
    if (asked.current === pair) return;
    asked.current = pair;
    void client.invalidateQueries({ queryKey, exact: true });
  }, [client, queryKey, want, have]);
};
