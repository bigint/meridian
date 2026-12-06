import { formatValue, type Range } from "@/components/charts/format";
import {
  change,
  type HistorySeries,
  type HistorySummary,
  lineOf,
  tileOf
} from "@/components/charts/history";
import { StatTile } from "@/components/charts/stat-tile";
import { SummaryTiles } from "@/components/charts/summary-tiles";
import { windowOf } from "@/components/service/window";
import { fleetNow, type RecentDeployment, tag, week } from "./figures";
import { useFleetHour } from "./fleet-now";

// The fleet's headline figures over the range, and the week's deploys.
export const FleetTiles = ({
  range,
  summary,
  series,
  deployments
}: {
  range: Range;
  summary: HistorySummary;
  series: HistorySeries | undefined;
  deployments: RecentDeployment[] | undefined;
}) => {
  // CPU and memory now, from the same read as the sidebar's.
  const fleet = fleetNow(useFleetHour());
  const memory = fleet?.memory;
  const deploys = deployments && week(deployments, Date.now());

  return (
    <SummaryTiles
      summary={summary}
      window={windowOf(range, summary)}
      keys={["requests", "error_rate", "p95"]}
      label="Fleet summary"
    >
      {deploys && (
        <StatTile
          label="Deploys, 7 days"
          value={`${deploys.succeeded} / ${deploys.finished}`}
          delta={{
            text: `${deploys.failed.length} failed`,
            tone: deploys.failed.length ? "bad" : "flat"
          }}
          note={
            deploys.failed.length
              ? `failed: ${deploys.failed.slice(0, 3).map(tag).join(", ")}${deploys.failed.length > 3 ? ", …" : ""}`
              : "failed: none"
          }
          spark={deploys.perDay}
          tone="3"
        />
      )}
      <StatTile
        label="Fleet CPU / memory"
        value={formatValue(fleet?.cpu, "percent")}
        delta={change(tileOf(summary, "cpu"))}
        note={
          memory
            ? `${formatValue(memory.used, "bytes")} of ${formatValue(memory.total, "bytes")} memory in use`
            : undefined
        }
        spark={lineOf(series, "cpu_percent")?.points}
        tone="1"
      />
    </SummaryTiles>
  );
};
