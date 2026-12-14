import { formatValue, type Range } from "@/components/charts/format";
import {
  change,
  type HistorySummary,
  tileOf
} from "@/components/charts/history";
import { StatTile } from "@/components/charts/stat-tile";
import { SummaryTiles } from "@/components/charts/summary-tiles";
import { windowOf } from "@/components/service/window";
import { fleetNow, type RecentDeployment, week } from "./figures";
import { useFleetHourRead } from "./fleet-now";

export const FleetTiles = ({
  range,
  summary,
  deployments
}: {
  range: Range;
  summary: HistorySummary;
  deployments: RecentDeployment[] | undefined;
}) => {
  const fleet = fleetNow(useFleetHourRead().data);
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
          value={String(deploys.perDay.reduce((a, b) => a + b, 0))}
        />
      )}
      <StatTile
        label="Fleet CPU"
        value={formatValue(fleet?.cpu, "percent")}
        delta={change(tileOf(summary, "cpu"))}
      />
    </SummaryTiles>
  );
};
