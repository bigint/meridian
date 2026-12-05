"use client";

import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useFollowContainers, useLive } from "@/lib/use-live";
import { asId, UUID_SOURCE } from "@/lib/uuid";

type LogView = components["schemas"]["LogView"];

// Where the feed stands: streaming (from some of the containers, past the
// most one page reads at once), on its way, or with nothing to stream.
export type FeedStatus = "streaming" | "partial" | "connecting" | "none";
type Batch = components["schemas"]["LiveBatch"];

// meridian-node names a service svc-<id>: its containers svc-<id>-<role>-<version> and
// the proxy's services svc-<id>-<role>.
const SERVICE = new RegExp(`^svc-(${UUID_SOURCE})(?:-|\\s|$)`, "i");
const serviceIdOf = (name: string): string | null =>
  asId(SERVICE.exec(name)?.[1]) ?? null;

// LiveFeed listens to the project's live stream: its containers' lines for
// logs, the proxy's request lines for HTTP. A line from one of services (the
// ones the filters keep) only says something happened; the explorer then
// reads the rows newer than its newest from history, so every row on screen
// is one the filters keep.
export const LiveFeed = ({
  projectId,
  source,
  services,
  onLines,
  onStatus
}: {
  projectId: string;
  source: "logs" | "http";
  services: ReadonlySet<string>;
  onLines: () => void;
  onStatus: (status: FeedStatus) => void;
}) => {
  const logs = useQuery({
    ...queries.projectLogs(projectId),
    enabled: source === "logs"
  });
  // A deploy starts new containers and retires the old ones, and a server
  // reports each change in its next snapshot: once the containers the
  // project's view would name differ from the ones it streams, it is read
  // again, so the feed follows the containers that run now.
  const containers = useQuery({
    ...queries.projectLogContainers(projectId),
    enabled: source === "logs"
  });
  useFollowContainers(
    queries.projectLogs(projectId).queryKey,
    logs.data,
    containers.data
  );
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
  return (
    <>
      <AutoRefresh />
      {/* No container to follow, no proxy, or no service the filters keep:
          nothing to stream. */}
      {view && !none && (
        <Stream
          key={`${view.stream}:${view.grant}`}
          view={view}
          services={services}
          onLines={onLines}
          onStatus={onStatus}
        />
      )}
    </>
  );
};

const Stream = ({
  view,
  services,
  onLines,
  onStatus
}: {
  view: LogView;
  services: ReadonlySet<string>;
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
      // A container's backlog is history the explorer already has.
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
          ? view.hidden > 0
            ? "partial"
            : "streaming"
          : status === "rejected"
            ? "none"
            : "connecting"
      )
  );
  return null;
};
