"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { RANGE_NOTE } from "@/components/charts/format";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { AlertBox, Badge, TimeAgo } from "@/components/page";
import { Dot } from "@/components/servers/dot";
import {
  HostCharts,
  HostTiles,
  TrafficCard
} from "@/components/servers/host-history";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useServer, useServerCrumbs } from "./frame";

type Source = components["schemas"]["CollectSource"];

// sourceTrouble says a source needs a look: it has an error, or dropped rows
// in the last hour. One that never shipped is fine, and so is one that is
// only quiet: logs come only when something prints.
const sourceTrouble = (source: Source | undefined): boolean => {
  return (
    source !== undefined &&
    (Boolean(source.last_error) || source.rows_dropped_1h > 0)
  );
};

// A server's overview: its host's history, and the machine.
export const ServerView = () => {
  const server = useServer();
  useServerCrumbs();
  const [range, setRange] = useRange();
  const observability = useQuery(queries.observability());
  const located = server.latitude !== null && server.longitude !== null;

  // Logs not stored: the logs source needs a look.
  const logsSource = observability.data?.servers.find(
    (s) => s.server_id === server.id
  )?.sources.logs;
  const lastBatch = logsSource?.last_batch_at;
  const logsStale = sourceTrouble(logsSource);
  const shipping = observability.data
    ? lastBatch
      ? { on: true, last: lastBatch }
      : { on: false, last: null }
    : null;

  return (
    <>
      {logsStale && (
        <AlertBox
          tone="warn"
          title="Logs aren't all being stored from this server."
        >
          <p>
            {logsSource?.last_error
              ? `${logsSource.last_error} `
              : `${logsSource?.rows_dropped_1h.toLocaleString("en-US")} rows were dropped in the last hour. `}
            Its containers keep running and live logs still work.
          </p>
        </AlertBox>
      )}

      <div className="flex flex-wrap items-center gap-3">
        <RangePicker value={range} onChange={setRange} />
        <span className="text-xs text-ink-muted">{RANGE_NOTE[range]}</span>
        <span className="ms-auto inline-flex items-center gap-2 text-xs text-ink-muted">
          <Dot tone="ok" />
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
            <CardHeader>
              <span>Machine</span>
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
                {server.public_ip && (
                  <>
                    <dt>Public IP</dt>
                    <dd>
                      <code>{server.public_ip}</code>
                    </dd>
                  </>
                )}
                {server.mesh_address && (
                  <>
                    <dt>Mesh</dt>
                    <dd>
                      <code>{server.mesh_address}</code>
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
                {shipping && (
                  <>
                    <dt>Log shipping</dt>
                    <dd className="flex flex-wrap items-center gap-1.5">
                      <Badge
                        tone={logsStale ? "warn" : shipping.on ? "ok" : "mute"}
                      >
                        {shipping.on ? "On" : "Not yet"}
                      </Badge>
                      {shipping.last && (
                        <span
                          className={
                            logsStale
                              ? "text-xs text-warn"
                              : "text-xs text-ink-muted"
                          }
                        >
                          last batch <TimeAgo time={shipping.last} />
                        </span>
                      )}
                    </dd>
                  </>
                )}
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
