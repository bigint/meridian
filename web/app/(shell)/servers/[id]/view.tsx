"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { AutoRefresh } from "@/components/auto-refresh";
import { StateBadge, StateIcon, VersionCell } from "@/components/board";
import { ConfirmButton } from "@/components/confirm-button";
import { Labels, PLACE_LABELS, Place } from "@/components/fleet";
import { Icon } from "@/components/icon";
import { LiveContainer, LiveServer } from "@/components/live-stats";
import { Badge, PageHeader, TimeAgo, TitledSection } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { Card, CardBody } from "@/components/ui/card";
import { Facts } from "@/components/ui/facts";
import { Panel, Split, SplitAside } from "@/components/ui/split";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { useAction } from "@/lib/api/action";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { removeServer } from "../changes";
import { LocationForm } from "./location-form";

// One server: what runs on it, live, and its place, labels and removal.
export function ServerView() {
  const id = useIdParam();
  const read = useQuery(queries.server(id));
  const remove = useAction({
    run: () => removeServer(id),
    done: () => ({
      notice: "Server removed. Its tokens no longer work.",
      to: "/servers"
    }),
    alert: true
  });
  const server = read.data;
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

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={server.name}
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
            <Place server={server} />
          </>
        }
      />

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
                        {p.version?.slice(0, 12)}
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
                    <EmptyRow columns={8}>No containers reported.</EmptyRow>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>
        </LiveServer>
        <SplitAside aria-label="Machine">
          <Panel>
            <TitledSection title="Machine">
              <Card>
                <CardBody>
                  <Facts>
                    <dt>Hostname</dt>
                    <dd>
                      <code>{server.hostname}</code>
                    </dd>
                    <dt>Agent</dt>
                    <dd>{server.agent_version ?? "No agent yet"}</dd>
                    <dt>Roles</dt>
                    <dd>
                      {server.roles.length > 0
                        ? server.roles.join(", ")
                        : "None"}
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
            </TitledSection>

            {hasLabels && (
              <TitledSection title="Labels">
                <div className="flex flex-wrap gap-1">
                  <Labels labels={server.labels} />
                </div>
              </TitledSection>
            )}

            <TitledSection title="Location on the map">
              <LocationForm
                id={server.id}
                latitude={server.latitude}
                longitude={server.longitude}
              />
              <p className="text-xs text-ink-muted">
                An agent that reports <code>lat</code> and <code>lng</code>{" "}
                labels overrides this on its next snapshot.
              </p>
            </TitledSection>

            <TitledSection title="Remove">
              <div>
                <ConfirmButton
                  message={`Remove ${server.name}? Its tokens stop working and it leaves the mesh. Its history stays.`}
                  variant="plain-danger"
                  size="small"
                  disabled={remove.isPending || remove.isSuccess}
                  onConfirm={() => remove.mutate()}
                >
                  Remove server
                </ConfirmButton>
              </div>
            </TitledSection>
          </Panel>
        </SplitAside>
      </Split>
    </div>
  );
}
