"use client";

import { useEffect } from "react";
import type { components } from "@/lib/api/schema";
import { useLive } from "@/lib/use-live";

export type LogView = components["schemas"]["LogView"];
export type LiveStatus = ReturnType<typeof useLive>;

// One frame of the proxy's lines from a source (a server's proxy), or word
// that it stopped (off) or was refused.
export type Batch = components["schemas"]["LiveBatch"];

// The live stream, when the page has a grant for it. It draws nothing.
export const LiveFeed = ({
  view,
  onBatch,
  onStatus
}: {
  view: LogView;
  onBatch: (batch: Batch) => void;
  onStatus: (status: LiveStatus) => void;
}) => {
  const status = useLive({ stream: view.stream, grant: view.grant }, (data) =>
    onBatch(data as Batch)
  );
  useEffect(() => onStatus(status), [status, onStatus]);
  return null;
};
