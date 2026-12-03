"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AutoRefresh } from "@/components/auto-refresh";
import { StateBadge, StateIcon, VersionCell } from "@/components/board";
import { RANGE_NOTE } from "@/components/charts/format";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { Sparkline } from "@/components/charts/sparkline";
import { ConfirmButton } from "@/components/confirm-button";
import { useCrumbs } from "@/components/crumbs";
import { Labels, PLACE_LABELS } from "@/components/fleet";
import { Icon } from "@/components/icon";
import { LiveContainer, LiveServer } from "@/components/live-stats";
import {
  AlertBox,
  Badge,
  PageHeader,
  TimeAgo,
  TitledSection
} from "@/components/page";
import { Pending } from "@/components/pending";
import { Dot } from "@/components/servers/dot";
import {
  HostCharts,
  HostTiles,
  TrafficCard
} from "@/components/servers/host-history";
import { sourceTrouble } from "@/components/settings/collection";
import { ButtonLink } from "@/components/ui/button";
import { Card, CardBody, CardHeader } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { Split } from "@/components/ui/split";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { useAction } from "@/lib/api/action";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { removeServer } from "../changes";
import { LocationForm } from "./location-form";

// One server: its host's history, what runs on it live, and its place,
// labels and removal.
export const ServerView = () => {
  const id = useIdParam();
  const [range, setRange] = useRange();
  const read = useQuery(queries.server(id));
  const observability = useQuery(queries.observability());
  const replicas = useQuery(
    queries.historySeries({
      scope: "server",
      id,
      metrics: "cpu",
      by: "replica",
      range
    })
  );
  const remove = useAction({
    run: () => removeServer(id),
    done: () => ({
      notice: "Server removed. Its tokens no longer work.",
      to: "/servers"
    }),
    alert: true
  });
  const server = read.data;
  useCrumbs([
    { label: "Servers", href: "/servers" },
    { label: server?.short_name ?? "Server" }
  ]);
  if (!server) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }
  const apps = new Map(server.board.apps.map((a) => [a.id, a]));
  const boardServer = server.board.servers.find((s) => s.id === server.id);
  // Every app here, not one board page of them.
  const cells = server.board.groups
    .flatMap((g) => g.cells)
    .sort((a, b) =>
      (apps.get(a.app_id)?.name ?? "").localeCompare(
        apps.get(b.app_id)?.name ?? ""
      )
    );
  const located = server.latitude !== null && server.longitude !== null;
  const hasLabels = Object.keys(server.labels).some(
    (k) => !PLACE_LABELS.includes(k)
  );
  const isControl = server.roles.includes("control");

  // The CPU line of a container, by the first 12 characters of its ID.
  const trendOf = (containerId: string) =>
    replicas.data?.series.find(
      (l) => l.group?.split("/")[1] === containerId.slice(0, 12)
    )?.points ?? [];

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

  const place = [
    server.labels.city,
    server.labels.region,
    server.labels.provider
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={server.short_name}
        meta={
          <>
            {server.stale ? (
              <Badge>
                <StateIcon state="stale" />
                Silent
              </Badge>
            ) : !server.reporting ? (
              <Badge>No agent yet</Badge>
            ) : (
              <Badge tone="ok">Reporting</Badge>
            )}{" "}
            {server.roles.map((r) => (
              <Badge key={r}>{r}</Badge>
            ))}
          </>
        }
      />
      <div className="-mt-3 flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-ink-muted">
        {place && <span>{place}</span>}
        <span className="font-mono">{server.hostname}</span>
        {isControl && <span>Runs Meridian itself</span>}
      </div>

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
                    <span className="text-ink-faint">not set</span>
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

          <Card>
            <CardHeader>
              <span>Location</span>
              <span className="text-xs font-normal text-ink-muted">
                shown on the map
              </span>
            </CardHeader>
            <CardBody>
              <LocationForm
                id={server.id}
                latitude={server.latitude}
                longitude={server.longitude}
              />
              <p className="text-xs text-ink-muted">
                An agent that reports <code>lat</code> and <code>lng</code>{" "}
                labels overrides this on its next snapshot.
              </p>
            </CardBody>
          </Card>
        </aside>
      </div>

      <Split>
        <LiveServer serverId={server.id}>
          <TitledSection title="Apps" count={cells.length}>
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Running</th>
                    <th scope="col">App</th>
                    <th scope="col">State</th>
                    <th scope="col">Roles</th>
                  </tr>
                </thead>
                <tbody>
                  {cells.map((cell) => (
                    <tr key={cell.app_id}>
                      <td>
                        <VersionCell
                          cell={cell}
                          app={apps.get(cell.app_id)}
                          server={boardServer}
                        />
                      </td>
                      <th scope="row">
                        <Link href={`/services/${cell.app_id}`}>
                          {apps.get(cell.app_id)?.name}
                        </Link>
                      </th>
                      <td>
                        <StateBadge state={cell.state} />
                      </td>
                      <td>{Object.keys(cell.role_states).join(", ")}</td>
                    </tr>
                  ))}
                  {cells.length === 0 && (
                    <EmptyRow columns={4}>Nothing assigned here.</EmptyRow>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>

          <TitledSection title="Containers" count={server.placements.length}>
            <p className="text-xs text-ink-muted">
              What runs with Kaji labels, as the agent last reported it. Stopped
              containers Kaji keeps from earlier deploys are left out.
            </p>
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Container</th>
                    <th scope="col">Version</th>
                    <th scope="col">State</th>
                    <th scope="col" className="text-end">
                      CPU
                    </th>
                    <th scope="col" className="text-end">
                      Memory
                    </th>
                    <th scope="col" className="text-end">
                      Network
                      <span className="sr-only"> in and out per second</span>
                    </th>
                    <th scope="col">CPU trend</th>
                    <th scope="col">Started</th>
                    <th scope="col">
                      <span className="sr-only">Logs</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {server.placements.map((p) => (
                    <tr key={p.id}>
                      <td>
                        <div>
                          {p.app ? (
                            <Link href={`/services/${p.app.id}`}>
                              {p.service}
                            </Link>
                          ) : (
                            p.service
                          )}
                          {p.kind !== "app" && (
                            <>
                              {" "}
                              <Badge>{p.kind}</Badge>
                            </>
                          )}
                          {p.role && (
                            <span className="text-ink-faint"> · {p.role}</span>
                          )}
                        </div>
                        {/* The long Kaji container name, cut short with
                            the full name in its tooltip. */}
                        <div
                          className="max-w-56 truncate font-mono text-xs text-ink-faint"
                          data-tooltip={p.name}
                        >
                          {p.name}
                        </div>
                      </td>
                      <td className="font-mono text-xs">
                        {p.deployment_id != null ? (
                          <Link href={`/deployments/${p.deployment_id}`}>
                            {p.version?.slice(0, 12) ?? "Deployment"}
                          </Link>
                        ) : p.version ? (
                          p.version.slice(0, 12)
                        ) : (
                          <span className="text-ink-faint">—</span>
                        )}
                      </td>
                      <td className="whitespace-nowrap">
                        {p.state}{" "}
                        {p.health === "unhealthy" ? (
                          <Badge tone="bad">unhealthy</Badge>
                        ) : (
                          p.health && (
                            <span className="text-ink-faint">· {p.health}</span>
                          )
                        )}
                      </td>
                      <LiveContainer
                        containerId={
                          p.state === "running" ? p.container_id : null
                        }
                      />
                      <td>
                        <Sparkline
                          points={trendOf(p.container_id)}
                          className="block h-5 w-14"
                          label={`CPU of ${p.name} over the selected range`}
                        />
                      </td>
                      <td className="whitespace-nowrap">
                        <TimeAgo time={p.started_at} />
                      </td>
                      <td>
                        <ButtonLink
                          href={`/placements/${p.id}/logs`}
                          prefetch={false}
                          variant="plain"
                          size="icon"
                          aria-label={`Logs of ${p.name}`}
                          data-tooltip="Logs"
                        >
                          <Icon name="logs" />
                        </ButtonLink>
                      </td>
                    </tr>
                  ))}
                  {server.placements.length === 0 && (
                    <EmptyRow columns={9}>No containers reported.</EmptyRow>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>
        </LiveServer>
      </Split>

      <div className="grid grid-cols-[repeat(auto-fit,minmax(min(380px,100%),1fr))] gap-4">
        <TrafficCard id={server.id} range={range} />
        <Card>
          <CardHeader>Danger zone</CardHeader>
          <CardBody>
            {isControl && (
              <AlertBox tone="warn">
                <p>
                  {server.short_name} runs Meridian itself (control role).
                  Removing it takes Meridian&apos;s own server off the mesh.
                </p>
              </AlertBox>
            )}
            <div className="flex flex-wrap items-center justify-between gap-4">
              <div className="min-w-60 flex-1">
                <div className="font-medium">Remove {server.short_name}</div>
                <div className="text-xs text-ink-muted">
                  Its tokens stop working and it leaves the mesh. Its history
                  stays.
                </div>
              </div>
              <ConfirmButton
                message={`Remove ${server.name}? Its tokens stop working and it leaves the mesh. Its history stays.`}
                variant="danger"
                disabled={remove.isPending || remove.isSuccess}
                onConfirm={() => remove.mutate()}
              >
                Remove server
              </ConfirmButton>
            </div>
          </CardBody>
        </Card>
      </div>
    </div>
  );
};
