"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { RANGE_NOTE } from "@/components/charts/format";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { Labels, PLACE_LABELS } from "@/components/fleet";
import { AlertBox, Badge, TimeAgo } from "@/components/page";
import { Dot } from "@/components/servers/dot";
import {
  HostCharts,
  HostTiles,
  TrafficCard
} from "@/components/servers/host-history";
import { sourceTrouble } from "@/components/settings/collection";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { queries } from "@/lib/api/queries";
import { useServer, useServerCrumbs } from "./frame";

// A server's overview: its host's history, the machine and its labels.
export const ServerView = () => {
  const server = useServer();
  useServerCrumbs();
  const [range, setRange] = useRange();
  const observability = useQuery(queries.observability());
  const located = server.latitude !== null && server.longitude !== null;
  const hasLabels = Object.keys(server.labels).some(
    (k) => !PLACE_LABELS.includes(k)
  );

  // Logs not stored: ClickHouse is connected and the logs source has an error
  // or dropped rows, by the rule Settings → Observability uses. A source that
  // never shipped, or one that is only quiet, is not a problem.
  const logsSource = observability.data?.servers.find(
    (s) => s.server_id === server.id
  )?.sources.logs;
  const lastBatch = logsSource?.last_batch_at;
  const logsStale =
    observability.data?.connected === true && sourceTrouble(logsSource);
  const shipping = observability.data?.connected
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
            Its containers keep running and live logs still work.{" "}
            <Link href="/settings/observability">
              See Settings → Observability
            </Link>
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

          {hasLabels && (
            <Card>
              <CardHeader>Labels</CardHeader>
              <CardBody>
                <div className="flex flex-wrap gap-1.5">
                  <Labels labels={server.labels} />
                </div>
              </CardBody>
            </Card>
          )}
        </aside>
      </div>

      <TrafficCard id={server.id} range={range} />
    </>
  );
};
