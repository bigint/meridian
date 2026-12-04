"use client";

import { useEffect, useRef, useState } from "react";
import { openLive } from "@/lib/live";

// Where a /live stream stands: waiting for the server's confirm, streaming,
// dropped and retrying, or turned down for good (only a reload can tell).
type LiveStatus = "connecting" | "connected" | "disconnected" | "rejected";

// Opens a /live stream while the component is mounted, hands each message
// to received and each change of status to changed. The stream reopens only
// when params change, not when the handlers do, so they may be inline
// functions.
export const useLive = (
  params: Record<string, string | number>,
  received: (data: unknown, type: string) => void,
  changed?: (status: LiveStatus) => void
): LiveStatus => {
  const [status, setStatus] = useState<LiveStatus>("connecting");
  const handlers = useRef({ received, changed });
  useEffect(() => {
    handlers.current = { received, changed };
  });

  const key = new URLSearchParams(
    Object.entries(params).map(([k, v]) => [k, String(v)])
  ).toString();

  // Another stream starts over at "connecting", not where the last one was.
  const [streaming, setStreaming] = useState(key);
  if (streaming !== key) {
    setStreaming(key);
    setStatus("connecting");
  }

  useEffect(() => {
    const update = (next: LiveStatus) => {
      setStatus(next);
      handlers.current.changed?.(next);
    };
    const live = openLive(Object.fromEntries(new URLSearchParams(key)), {
      received: (data, type) => handlers.current.received(data, type),
      connected: () => update("connected"),
      disconnected: () => update("disconnected"),
      rejected: () => update("rejected")
    });
    return () => live.close();
  }, [key]);

  return status;
};
