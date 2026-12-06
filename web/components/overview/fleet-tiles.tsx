import {
  deltaOf,
  errorTone,
  formatValue,
  RANGE_MS,
  type Range
} from "@/components/charts/format";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import {
  fleetNow,
  type HistorySeries,
  type HistorySummary,
  last,
  line,
  type RecentDeployment,
  tag,
  tile,
  values,
  week
} from "./figures";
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
  const now = Date.now();
  const minutes = (summary.to - summary.from) / 60 || RANGE_MS[range] / 60000;
  const requests = tile(summary, "requests");
  const errors = tile(summary, "error_rate");
  const p95 = tile(summary, "p95");
  const cpu = tile(summary, "cpu");
  const perMin = (v: number | null | undefined) =>
    v == null ? null : v / minutes;

  const errorNote = errors?.value === 0 ? "no 5xx in this range" : undefined;
  const p50 = last(values(line(series, "p50")));
  const p99 = last(values(line(series, "p99")));
  // CPU and memory now, from the same read as the sidebar's.
  const fleet = fleetNow(useFleetHour());
  const memory = fleet?.memory;
  const deploys = deployments && week(deployments, now);

  return (
    <StatGrid label="Fleet summary">
      <StatTile
        label="Requests"
        value={formatValue(perMin(requests?.value), "req/min")}
        delta={deltaOf(requests?.value, requests?.previous, {
          unit: "req/min",
          better: "up",
          relative: true
        })}
        note={`vs. previous ${range}`}
        spark={requests?.spark}
        tone="1"
      />
      <StatTile
        label="Error rate"
        value={formatValue(errors?.value, "percent")}
        delta={deltaOf(errors?.value, errors?.previous, {
          unit: "percent",
          better: "down"
        })}
        note={errorNote}
        spark={errors?.spark}
        tone={errorTone(errors?.value)}
      />
      <StatTile
        label="p95 latency"
        value={formatValue(p95?.value, "ms")}
        delta={deltaOf(p95?.value, p95?.previous, {
          unit: "ms",
          better: "down"
        })}
        note={
          p50 != null && p99 != null
            ? `latest p50 ${formatValue(p50, "ms")} · p99 ${formatValue(p99, "ms")}`
            : undefined
        }
        spark={p95?.spark}
        tone="2"
      />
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
        delta={deltaOf(cpu?.value, cpu?.previous, {
          unit: "percent",
          relative: true
        })}
        note={
          memory
            ? `${formatValue(memory.used, "bytes")} of ${formatValue(memory.total, "bytes")} memory in use`
            : undefined
        }
        spark={line(series, "cpu_percent")?.points}
        tone="1"
      />
    </StatGrid>
  );
};
