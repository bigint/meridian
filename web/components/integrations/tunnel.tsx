import { Icon, type IconName } from "@/components/icon";
import { Badge, TimeAgo } from "@/components/page";
import type { Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";

export type Tunnel = components["schemas"]["IntegrationTunnel"];

// How Cloudflare's word for a tunnel looks. A word we don't know, or none yet,
// is quiet.
const states: Record<string, { tone: Tone; icon: IconName }> = {
  healthy: { tone: "ok", icon: "in_sync" },
  degraded: { tone: "warn", icon: "warn" },
  down: { tone: "bad", icon: "bad" },
  inactive: { tone: "mute", icon: "unknown" }
};

// The Cloudflare card's tunnel rows. No tunnel is a normal state: Meridian
// makes it once a token is saved.
export function TunnelFacts({ tunnels }: { tunnels: Tunnel[] }) {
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
    tone: "mute" as Tone,
    icon: "unknown" as IconName
  };
  return (
    <>
      <dt>Tunnel</dt>
      <dd className="flex flex-wrap items-center gap-2">
        <span className="font-mono">{tunnel.name}</span>
        <Badge tone={state.tone}>
          <Icon name={state.icon} />
          {tunnel.status ?? "Not checked yet"}
        </Badge>
      </dd>
      <dt>Connections</dt>
      <dd>
        {tunnel.connections}{" "}
        <span className="text-xs text-ink-muted">
          open from the nodes&apos; connectors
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
}
