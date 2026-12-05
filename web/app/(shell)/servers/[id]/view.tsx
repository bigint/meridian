"use client";

import Link from "next/link";
import { RANGE_NOTE } from "@/components/charts/format";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { Badge, TimeAgo } from "@/components/page";
import {
  HostCharts,
  HostTiles,
  TrafficCard
} from "@/components/servers/host-history";
import { Alert } from "@/components/ui/alert";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import type { components } from "@/lib/api/schema";
import { formatNumber } from "@/lib/text";
import { useServer, useServerCrumbs } from "./frame";

type Shipping = components["schemas"]["LogShipping"];

// sourceTrouble says a source needs a look: it has an error, or dropped rows
// in the last hour. One that never shipped is fine, and so is one that is
// only quiet: logs come only when something prints.
const sourceTrouble = (source: Shipping | null): boolean => {
  return (
    source !== null &&
    (Boolean(source.last_error) || source.rows_dropped_1h > 0)
  );
};

// A server's overview: its host's history, and the machine.
export const ServerView = () => {
  const server = useServer();
  useServerCrumbs();
  const [range, setRange] = useRange();
  const located = server.latitude !== null && server.longitude !== null;

  // Logs not stored: the logs source needs a look.
  const logsSource = server.log_shipping;
  const lastBatch = logsSource?.last_batch_at;
  const logsStale = sourceTrouble(logsSource);

  return (
    <>
      {logsStale && (
        <Alert
          tone="warn"
          title="Logs aren't all being stored from this server."
        >
          <p>
            {logsSource?.last_error
              ? `${logsSource.last_error} `
              : `${formatNumber(logsSource?.rows_dropped_1h ?? 0)} rows were dropped in the last hour. `}
            Its containers keep running and live logs still work.
          </p>
        </Alert>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
          <span
            aria-hidden="true"
            className="inline-block h-3 w-0 shrink-0 border-s border-dashed border-info"
          />
          Deploys to this server are marked on every chart
        </span>
      </div>

      <HostTiles id={server.id} range={range} />

      <div className="flex flex-wrap items-start gap-4">
        <div className="min-w-0 grow-999 basis-150">
          <HostCharts id={server.id} range={range} />
        </div>
        <aside
          className="flex min-w-0 grow basis-75 flex-col gap-4"
          aria-label="Server details"
        >
          <Card>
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
                {server.tailnet_name && (
                  <>
                    <dt>Tailnet</dt>
                    <dd>
                      <code>{server.tailnet_name}</code>
                    </dd>
                  </>
                )}
                {server.tailnet_ip && (
                  <>
                    <dt>Tailnet IP</dt>
                    <dd>
                      <code>{server.tailnet_ip}</code>
                    </dd>
                  </>
                )}
                {server.subnet && (
                  <>
                    <dt>Subnet</dt>
                    <dd>
                      <code>{server.subnet}</code>
                      {server.subnet_routed === false && (
                        <span className="text-xs text-ink-muted">
                          {" "}
                          <Badge tone="warn">Not routed</Badge> Approve this
                          route in Tailscale&apos;s admin console: until then no
                          other node reaches its apps.
                        </span>
                      )}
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
                        logsStale
                          ? "text-xs text-warn"
                          : "text-xs text-ink-muted"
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
        </aside>
      </div>

      <TrafficCard id={server.id} range={range} />
    </>
  );
};
