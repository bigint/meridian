"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { RangePicker, useRange } from "@/components/charts/range-picker";
import { Sparkline } from "@/components/charts/sparkline";
import { Icon } from "@/components/icon";
import { LiveContainer, LiveServer } from "@/components/live-stats";
import { Badge, TimeAgo, TitledSection } from "@/components/page";
import { ButtonLink } from "@/components/ui/button";
import { Split } from "@/components/ui/split";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { NoValue, Truncate } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import { sentenceCase } from "@/lib/text";
import { useServer, useServerCrumbs } from "../frame";

// A server's containers, live: the host's figures now, then every
// container Meridian deployed, with its own and its CPU over the range.
export const ServerContainersView = () => {
  const server = useServer();
  useServerCrumbs({ label: "Containers" });
  const [range, setRange] = useRange();
  const replicas = useQuery(
    queries.historySeries({
      scope: "server",
      id: server.id,
      metrics: "cpu",
      by: "replica",
      range
    })
  );

  // The CPU line of a container, by the first 12 characters of its ID.
  const trendOf = (containerId: string) =>
    replicas.data?.series.find(
      (l) => l.group?.split("/")[1] === containerId.slice(0, 12)
    )?.points ?? [];

  return (
    <Split>
      <LiveServer serverId={server.id}>
        <TitledSection title="Containers" count={server.placements.length}>
          <div className="flex flex-wrap items-center gap-3">
            <p className="text-xs text-ink-muted">
              What Meridian deployed, as the agent last reported it. Stopped
              containers Meridian keeps from earlier deploys are left out.
            </p>
            <span className="ms-auto inline-flex items-center gap-3">
              <span className="text-xs text-ink-muted">CPU trend over</span>
              <RangePicker value={range} onChange={setRange} />
            </span>
          </div>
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
                        {p.service_id != null ? (
                          <Link href={`/services/${p.service_id}`}>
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
                      {/* The long container name Meridian gives it, cut short with the
                          full name in its tooltip. */}
                      <div className="text-xs text-ink-faint">
                        <Truncate text={p.name} mono className="max-w-56" />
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
                        <NoValue />
                      )}
                    </td>
                    <td className="whitespace-nowrap">
                      {p.state && sentenceCase(p.state)}{" "}
                      {p.health === "unhealthy" ? (
                        <Badge tone="bad">Unhealthy</Badge>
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
  );
};
