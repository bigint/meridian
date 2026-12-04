"use client";

import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useLive } from "@/lib/use-live";

type LogView = components["schemas"]["LogView"];

// Where the feed stands: streaming, on its way, or with nothing to stream.
export type FeedStatus = "streaming" | "connecting" | "none";
type Batch = { source: number; backlog?: boolean; lines?: { m: string }[] };

// meridian-node names an app svc-<id>: its containers svc-<id>-<role>-<version> and
// the proxy's services svc-<id>-<role>.
const serviceIdOf = (name: string): number | null => {
  const match = /^svc-(\d+)(?:-|\s|$)/.exec(name);
  return match ? Number(match[1]) : null;
};

// LiveFeed listens to the project's live stream: its containers' lines for
// logs, the proxy's request lines for HTTP. A line from one of services (the
// ones the query can keep) only says something happened; the explorer then
// reads the rows newer than its newest from history, so every row on screen
// is one the query keeps.
export const LiveFeed = ({
  projectId,
  source,
  services,
  onLines,
  onStatus
}: {
  projectId: number;
  source: "logs" | "http";
  services: ReadonlySet<number>;
  onLines: () => void;
  onStatus: (status: FeedStatus) => void;
}) => {
  const logs = useQuery({
    ...queries.projectLogs(projectId),
    enabled: source === "logs"
  });
  const traffic = useQuery({
    ...queries.traffic(),
    enabled: source === "http"
  });
  const view = source === "logs" ? logs.data : traffic.data;
  const none =
    view !== undefined && (view.sources.length === 0 || services.size === 0);
  useEffect(() => {
    if (none) onStatus("none");
  }, [none, onStatus]);
  // No container to follow, no proxy, or no service the query keeps:
  // nothing to stream.
  if (!view || none) return null;
  return (
    <Stream
      key={`${view.stream}:${view.grant}`}
      view={view}
      services={services}
      onLines={onLines}
      onStatus={onStatus}
    />
  );
};

const Stream = ({
  view,
  services,
  onLines,
  onStatus
}: {
  view: LogView;
  services: ReadonlySet<number>;
  onLines: () => void;
  onStatus: (status: FeedStatus) => void;
}) => {
  // Each container's service, from its title ("svc-<id>-<role>-<version>
  // on <server>").
  const serviceOf = new Map(
    view.sources.map((s) => [s.id, serviceIdOf(s.title)])
  );
  useLive(
    { stream: view.stream, grant: view.grant },
    (raw) => {
      const batch = raw as Batch;
      // A container's backlog is history the query already has.
      if (batch.backlog || !batch.lines?.length) return;
      if (view.stream === "logs") {
        const id = serviceOf.get(batch.source);
        if (id != null && services.has(id)) onLines();
        return;
      }
      // The proxy serves every project: keep the requests to the services asked.
      const ours = batch.lines.some((line) => {
        try {
          const parsed = JSON.parse(line.m) as { service?: unknown };
          const id =
            typeof parsed.service === "string"
              ? serviceIdOf(parsed.service)
              : null;
          return id !== null && services.has(id);
        } catch {
          return false;
        }
      });
      if (ours) onLines();
    },
    (status) =>
      onStatus(
        status === "connected"
          ? "streaming"
          : status === "rejected"
            ? "none"
            : "connecting"
      )
  );
  return null;
};
