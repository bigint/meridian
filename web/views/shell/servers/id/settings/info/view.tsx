import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { SettingsTab } from "@/components/settings/layout";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { useServer, useServerCrumbs } from "../../frame";
import { sourceTrouble } from "../../log-shipping";

export const ServerInfoView = () => {
  const server = useServer();
  useServerCrumbs(
    { label: "Settings", href: `/servers/${server.id}/settings` },
    { label: "Info" }
  );
  const located = server.latitude !== null && server.longitude !== null;
  const lastBatch = server.log_shipping?.last_batch_at;
  const logsStale = sourceTrouble(server.log_shipping);

  return (
    <SettingsTab title="Info">
      <Card>
        <CardHeader title="Info">
          <span className="text-xs font-normal text-ink-muted">
            from the agent
          </span>
        </CardHeader>
        <CardBody>
          <Facts>
            <dt>Hostname</dt>
            <dd>
              <code>{server.hostname}</code>
            </dd>
            <dt>Private address</dt>
            <dd className="flex flex-wrap items-center gap-1.5">
              {server.private_address ? (
                <>
                  <code>{server.private_name ?? server.private_address}</code>
                  {server.private_name && (
                    <span className="text-xs text-ink-muted">
                      {server.private_address}
                    </span>
                  )}
                </>
              ) : (
                "None: it runs alone"
              )}
            </dd>
            {server.subnet && (
              <>
                <dt>Subnet</dt>
                <dd>
                  <code>{server.subnet}</code>
                </dd>
              </>
            )}
            <dt>Agent</dt>
            <dd>
              {server.agent_version ? (
                <Badge mono tone="ok">
                  {server.agent_version}
                </Badge>
              ) : (
                "No agent yet"
              )}
            </dd>
            <dt>Log shipping</dt>
            <dd className="flex flex-wrap items-center gap-1.5">
              <Badge tone={logsStale ? "warn" : lastBatch ? "ok" : "mute"}>
                {lastBatch ? "On" : "Not yet"}
              </Badge>
              {lastBatch && (
                <span
                  className={
                    logsStale ? "text-xs text-warn" : "text-xs text-ink-muted"
                  }
                >
                  last batch <TimeAgo time={lastBatch} />
                </span>
              )}
            </dd>
            <dt>Roles</dt>
            <dd>
              {server.roles.length > 0 ? server.roles.join(", ") : "None"}
            </dd>
            <dt>Last seen</dt>
            <dd>
              <TimeAgo time={server.last_seen_at} />
            </dd>
            <dt>Location</dt>
            <dd>
              {located ? (
                `${server.latitude}, ${server.longitude}`
              ) : (
                <Link href={`/servers/${server.id}/settings/location`}>
                  Set a location
                </Link>
              )}
            </dd>
          </Facts>
        </CardBody>
      </Card>
    </SettingsTab>
  );
};
