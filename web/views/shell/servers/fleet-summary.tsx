import { useQuery } from "@tanstack/react-query";
import { formatValue, type Range } from "@/components/charts/format";
import { change, tileOf } from "@/components/charts/history";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { useFleetHourRead } from "@/components/overview/fleet-now";
import { fleetHost } from "@/components/servers/stats";
import { NoValue } from "@/components/ui/text";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { useServersNow } from "./use-fleet";

type Server = components["schemas"]["ServerSummary"];

type Agents = {
  release: string | null;
  behind: number;
};

export const useFleetSummaryReads = (range: Range) => {
  const now = useServersNow();
  const hour = useFleetHourRead();
  const summary = useQuery(queries.historySummary({ scope: "fleet", range }));
  return { now, hour, summary };
};

export const FleetSummary = ({
  servers,
  agents,
  range
}: {
  servers: Server[];
  agents: Agents;
  range: Range;
}) => {
  const { now, hour, summary } = useFleetSummaryReads(range);
  const fleet = fleetHost(hour.data);

  const silent = servers.filter((s) => s.stale);
  const reporting = servers.filter((s) => s.reporting && !s.stale);
  const containers = servers.reduce((n, s) => n + s.running, 0);
  const hosting = servers.filter((s) => s.running > 0).length;

  const cpu = tileOf(summary.data, "cpu");
  const memory = tileOf(summary.data, "memory");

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
            delta={change(cpu)}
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
            delta={change(memory)}
          />
        </>
      )}
      {now.data && (
        <StatTile
          label="Disk"
          value={
            fleet.disk != null ? formatValue(fleet.disk, "bytes") : <NoValue />
          }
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
      />
      <StatTile
        label="Agent versions"
        value={agents.release ?? <NoValue />}
        delta={
          agents.behind > 0
            ? { text: `${agents.behind} behind`, tone: "bad" }
            : undefined
        }
      />
    </StatGrid>
  );
};
