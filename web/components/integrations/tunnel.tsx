import { TimeAgo } from "@/components/page";
import { StatusBadge } from "@/components/ui/status";
import type { components } from "@/lib/api/schema";
import type { Look } from "@/lib/states";
import { formatNumber, sentenceCase } from "@/lib/text";

type Tunnel = components["schemas"]["IntegrationTunnel"];

// How Cloudflare's word for a tunnel looks. A word we don't know, or none yet,
// is quiet.
const states: Record<string, Omit<Look, "label">> = {
  healthy: { tone: "ok", icon: "in_sync" },
  degraded: { tone: "warn", icon: "warn" },
  down: { tone: "bad", icon: "bad" },
  inactive: { tone: "mute", icon: "unknown" }
};

// The Cloudflare card's tunnel rows. No tunnel is a normal state: Meridian
// makes it once a token is saved.
export const TunnelFacts = ({ tunnels }: { tunnels: Tunnel[] }) => {
  const tunnel = tunnels[0];
  if (!tunnel) {
    return (
      <>
        <dt>Tunnel</dt>
        <dd className="text-ink-muted">None yet</dd>
      </>
    );
  }
  const state = (tunnel.status && states[tunnel.status]) || {
    tone: "mute",
    icon: "unknown"
  };
  return (
    <>
      <dt>Tunnel</dt>
      <dd className="flex flex-wrap items-center gap-2">
        <span className="font-mono">{tunnel.name}</span>
        <StatusBadge
          {...state}
          label={
            tunnel.status ? sentenceCase(tunnel.status) : "Not checked yet"
          }
        />
      </dd>
      <dt>Connections</dt>
      <dd>
        {formatNumber(tunnel.connections)}{" "}
        <span className="text-xs text-ink-muted">
          open from the servers&apos; connectors
        </span>
      </dd>
      <dt>Checked</dt>
      <dd>
        <TimeAgo time={tunnel.checked_at} />
      </dd>
      {tunnel.error && (
        <>
          <dt>Problem</dt>
          <dd className="text-bad">{tunnel.error}</dd>
        </>
      )}
    </>
  );
};
