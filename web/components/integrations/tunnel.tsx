import { TimeAgo } from "@/components/page";
import { StatusBadge } from "@/components/ui/status";
import type { CloudflareTunnel } from "@/lib/api/types";
import type { Look } from "@/lib/states";
import { formatNumber, sentenceCase } from "@/lib/text";

const states: Record<string, Omit<Look, "label">> = {
  healthy: { tone: "ok", icon: "in_sync" },
  degraded: { tone: "warn", icon: "warn" },
  down: { tone: "bad", icon: "bad" },
  inactive: { tone: "mute", icon: "unknown" }
};

const look = (tunnel: CloudflareTunnel) =>
  (tunnel.status && states[tunnel.status]) || { tone: "mute", icon: "unknown" };

/** The fleet's one tunnel; its edges run its connectors. */
export const TunnelFacts = ({
  tunnel
}: {
  tunnel: CloudflareTunnel | null;
}) => (
  <>
    <dt>Tunnel</dt>
    {tunnel ? (
      <dd className="flex flex-col gap-1">
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-mono">{tunnel.name}</span>
          <StatusBadge
            {...look(tunnel)}
            label={
              tunnel.status ? sentenceCase(tunnel.status) : "Not checked yet"
            }
          />
        </span>
        <span className="text-xs text-ink-muted">
          {formatNumber(tunnel.connections)} open from its edges&apos;
          connectors, checked <TimeAgo time={tunnel.checked_at} />
        </span>
        {tunnel.error && <span className="text-bad">{tunnel.error}</span>}
      </dd>
    ) : (
      <dd className="text-ink-muted">None yet</dd>
    )}
  </>
);
