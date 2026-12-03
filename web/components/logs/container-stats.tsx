"use client";

import { useState } from "react";
import { formatValue } from "@/components/charts/format";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { useLive } from "@/lib/use-live";

// One container's numbers in a frame the server's agent streams on /live.
type Stats = {
  id: string;
  cpu_cores?: number;
  memory_used?: number;
  memory_limit?: number;
  net_rx?: number;
  net_tx?: number;
};
type Frame = {
  host?: { cores?: number } | null;
  containers?: Stats[];
};

const WINDOW = 60; // frames kept for the sparklines

const percent = (part: number | undefined, whole: number | undefined) =>
  part != null && whole ? `${Math.round((part / whole) * 100)}%` : undefined;

// A container's CPU, memory and network, live: each tile's number is the
// latest frame, its sparkline the frames since the page opened.
export const ContainerStats = ({
  serverId,
  containerId
}: {
  serverId: number;
  containerId: string;
}) => {
  const [frames, setFrames] = useState<{ stats: Stats; cores?: number }[]>([]);
  useLive({ stream: "stats", server_id: serverId }, (data) => {
    const frame = data as Frame;
    const stats = frame.containers?.find((c) => c.id === containerId);
    if (!stats) return;
    setFrames((was) =>
      [...was, { stats, cores: frame.host?.cores }].slice(-WINDOW)
    );
  });
  const last = frames.at(-1);
  const s = last?.stats;
  const spark = (pick: (s: Stats) => number | undefined) =>
    frames.map((f) => pick(f.stats) ?? null);
  const cpuShare = percent(s?.cpu_cores, last?.cores);
  const memoryShare = percent(s?.memory_used, s?.memory_limit);
  return (
    <StatGrid label="Live container stats">
      <StatTile
        label="CPU"
        value={formatValue(s?.cpu_cores, "cores")}
        delta={cpuShare ? { text: cpuShare, tone: "flat" } : undefined}
        spark={spark((x) => x.cpu_cores)}
        note={last?.cores ? `of ${last.cores} host cores` : undefined}
      />
      <StatTile
        label="Memory"
        value={formatValue(s?.memory_used, "bytes")}
        delta={memoryShare ? { text: memoryShare, tone: "flat" } : undefined}
        spark={spark((x) => x.memory_used)}
        tone="3"
        note={
          s?.memory_limit
            ? `of ${formatValue(s.memory_limit, "bytes")}`
            : "No memory limit"
        }
      />
      <StatTile
        label="Net in"
        value={formatValue(s?.net_rx, "bytes_per_s")}
        spark={spark((x) => x.net_rx)}
        tone="2"
      />
      <StatTile
        label="Net out"
        value={formatValue(s?.net_tx, "bytes_per_s")}
        spark={spark((x) => x.net_tx)}
      />
    </StatGrid>
  );
};
