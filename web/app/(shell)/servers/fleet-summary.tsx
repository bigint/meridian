"use client";

import { useQuery } from "@tanstack/react-query";
import { deltaOf, formatValue, type Range } from "@/components/charts/format";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { NoValue } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { useFleetHost, useServersNow } from "./use-fleet";

type Server = components["schemas"]["ServerSummary"];

// The agent versions in play: Meridian's release (none in development),
// whether any agent has reported, how many run the release and how many are
// behind it.
type Agents = {
  release: string | null;
  reported: boolean;
  onRelease: number;
  behind: number;
};

// The fleet's key figures: who reports, CPU, memory, disk, containers and
// agent versions.
export const FleetSummary = ({
  servers,
  agents,
  range
}: {
  servers: Server[];
  agents: Agents;
  range: Range;
}) => {
  const now = useServersNow();
  const fleet = useFleetHost();
  const summary = useQuery(queries.historySummary({ scope: "fleet", range }));
  const total = useQuery(
    queries.historySeries({ scope: "fleet", metrics: "disk_used", range })
  );

  const silent = servers.filter((s) => s.stale);
  const reporting = servers.filter((s) => s.reporting && !s.stale);
  const containers = servers.reduce((n, s) => n + s.running, 0);
  const hosting = servers.filter((s) => s.running > 0).length;

  const tile = (key: string) => summary.data?.tiles.find((t) => t.key === key);
  const cpu = tile("cpu");
  const memory = tile("memory");

  return (
    <StatGrid label="Fleet summary">
      <StatTile
        label="Servers reporting"
        value={
          <>
            {reporting.length}{" "}
            <span className="text-xs font-normal text-ink-muted">
              of {servers.length}
            </span>
          </>
        }
        delta={
          silent.length > 0
            ? { text: `${silent.length} silent`, tone: "bad" }
            : undefined
        }
        note={
          silent[0]
            ? `${silent[0].short_name} quiet since last report`
            : "Every server is reporting"
        }
      />
      {summary.data && (
        <>
          <StatTile
            label="CPU cores used"
            value={
              <>
                {fleet.coresUsed != null ? (
                  fleet.coresUsed.toFixed(1)
                ) : (
                  <NoValue />
                )}{" "}
                {fleet.cores != null && (
                  <span className="text-xs font-normal text-ink-muted">
                    of ≈{fleet.cores}
                  </span>
                )}
              </>
            }
            delta={deltaOf(cpu?.value, cpu?.previous, { unit: "cores" })}
            spark={cpu?.spark}
            note="Now; the change is the range's average against the one before"
          />
          <StatTile
            label="Memory"
            value={
              <>
                {fleet.memory != null ? (
                  formatValue(fleet.memory, "bytes")
                ) : (
                  <NoValue />
                )}{" "}
                {fleet.memoryTotal != null && (
                  <span className="text-xs font-normal text-ink-muted">
                    of ≈{formatValue(fleet.memoryTotal, "bytes")}
                  </span>
                )}
              </>
            }
            delta={deltaOf(memory?.value, memory?.previous, { unit: "bytes" })}
            spark={memory?.spark}
            tone="3"
            note={
              fleet.memory != null && fleet.memoryTotal
                ? `${Math.round((fleet.memory / fleet.memoryTotal) * 100)}% of the fleet's memory`
                : undefined
            }
          />
        </>
      )}
      {now.data && (
        <StatTile
          label="Disk"
          value={
            fleet.disk != null ? formatValue(fleet.disk, "bytes") : <NoValue />
          }
          spark={total.data?.series[0]?.points}
          tone="2"
          note="Used across the fleet"
        />
      )}
      <StatTile
        label="Containers"
        value={
          <>
            {containers}{" "}
            <span className="text-xs font-normal text-ink-muted">
              on {pluralize(hosting, "server")}
            </span>
          </>
        }
        tone="2"
        note="Running, as the agents last reported"
      />
      <StatTile
        label="Agent versions"
        value={agents.release ?? <NoValue />}
        delta={
          agents.behind > 0
            ? { text: `${agents.behind} behind`, tone: "bad" }
            : undefined
        }
        note={
          !agents.reported
            ? "No agent has reported"
            : agents.release
              ? `${agents.onRelease} of ${servers.length} on Meridian's release`
              : "Meridian is a development build"
        }
      />
    </StatGrid>
  );
};
