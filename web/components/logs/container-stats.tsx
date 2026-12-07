import { useState } from "react";
import { formatValue } from "@/components/charts/format";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import type { components } from "@/lib/api/schema";
import { useLive } from "@/lib/use-live";

type Stats = components["schemas"]["LiveContainerStats"];
type Frame = components["schemas"]["LiveStats"];

const percent = (part: number | undefined, whole: number | undefined) =>
  part != null && whole ? `${Math.round((part / whole) * 100)}%` : undefined;

export const ContainerStats = ({
  serverId,
  containerId
}: {
  serverId: string;
  containerId: string;
}) => {
  const [last, setLast] = useState<{ stats: Stats; cores?: number }>();
  useLive({ stream: "stats", server_id: serverId }, (data) => {
    const frame = data as Frame;
    const stats = frame.containers.find((c) => c.id === containerId);
    if (!stats) return;
    setLast({ stats, cores: frame.host?.cores });
  });
  const s = last?.stats;
  const cpuShare = percent(s?.cpu_cores, last?.cores);
  const memoryShare = percent(s?.memory_used, s?.memory_limit);
  return (
    <StatGrid label="Live container stats">
      <StatTile
        label="CPU"
        value={formatValue(s?.cpu_cores, "cores")}
        delta={cpuShare ? { text: cpuShare, tone: "flat" } : undefined}
      />
      <StatTile
        label="Memory"
        value={formatValue(s?.memory_used, "bytes")}
        delta={memoryShare ? { text: memoryShare, tone: "flat" } : undefined}
      />
      <StatTile label="Net in" value={formatValue(s?.net_rx, "bytes/s")} />
      <StatTile label="Net out" value={formatValue(s?.net_tx, "bytes/s")} />
    </StatGrid>
  );
};
