import { Link } from "@/components/link";
import { Badge, TimeAgo } from "@/components/page";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { useServer, useServerCrumbs } from "../frame";
import { sourceTrouble } from "../log-shipping";

export const ServerMachineView = () => {
  const server = useServer();
  useServerCrumbs({ label: "Machine" });
  const located = server.latitude !== null && server.longitude !== null;
  const lastBatch = server.log_shipping?.last_batch_at;
  const logsStale = sourceTrouble(server.log_shipping);

  return (
    <Card className="max-w-2xl">
      <CardHeader title="Machine">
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
          {server.mesh_address && (
            <>
              <dt>Mesh</dt>
              <dd>
                <code>{server.mesh_address}</code>
              </dd>
            </>
          )}
          <dt>Dialled at</dt>
          <dd>
            {server.endpoint ? (
              <code>{server.endpoint}</code>
            ) : (
              "Behind NAT: it dials the others"
            )}
          </dd>
          {server.lan_address && (
            <>
              <dt>LAN</dt>
              <dd>
                <code>{server.lan_address}</code>
              </dd>
            </>
          )}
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
            {server.interval_seconds != null && (
              <span className="text-xs text-ink-muted">
                {" "}
                every {server.interval_seconds} s
              </span>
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
          <dd>{server.roles.length > 0 ? server.roles.join(", ") : "None"}</dd>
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
  );
};
