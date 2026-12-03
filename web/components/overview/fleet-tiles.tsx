"use client";

import { formatValue, RANGE_MS, type Range } from "@/components/charts/format";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import type { components } from "@/lib/api/schema";
import {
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
import { useFleetNow } from "./fleet-now";

type TopRow = components["schemas"]["HistoryTopRow"];
type Delta = { text: string; tone: "good" | "bad" | "flat" };

// A change as a share of the previous figure: "+11%", or "flat" within 1%.
// up says which way is good, or null when neither is.
const relative = (
  value: number | null | undefined,
  previous: number | null | undefined,
  up: boolean | null
): Delta | undefined => {
  if (value == null || previous == null || previous === 0) return undefined;
  const change = (value - previous) / previous;
  if (Math.abs(change) < 0.01) return { text: "flat", tone: "flat" };
  const text = `${change > 0 ? "+" : "−"}${Math.round(Math.abs(change) * 100)}%`;
  if (up === null) return { text, tone: "flat" };
  return { text, tone: change > 0 === up ? "good" : "bad" };
};

// A change in the figure's own unit: "+0.2 pt", "−18 ms". Lower is good.
const absolute = (
  value: number | null | undefined,
  previous: number | null | undefined,
  unit: "pt" | "ms"
): Delta | undefined => {
  if (value == null || previous == null) return undefined;
  const change = value - previous;
  const shown =
    unit === "pt"
      ? Math.round(Math.abs(change) * 10) / 10
      : Math.round(Math.abs(change));
  if (shown === 0) return { text: "flat", tone: "flat" };
  return {
    text: `${change > 0 ? "+" : "−"}${shown} ${unit}`,
    tone: change > 0 ? "bad" : "good"
  };
};

// The fleet's headline figures over the range, and the week's deploys.
export const FleetTiles = ({
  range,
  summary,
  series,
  top,
  deployments
}: {
  range: Range;
  summary: HistorySummary;
  series: HistorySeries | undefined;
  top: TopRow[] | undefined;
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

  // The path that served most of the 5xx: named only when it holds at least
  // half of the range's 5xx (requests times the rate), so the note never
  // claims more than the top rows show.
  const total5xx =
    requests?.value != null && errors?.value != null
      ? (requests.value * errors.value) / 100
      : null;
  const worst = top
    ?.filter((r) => r.errors > 0)
    .sort((a, b) => b.errors - a.errors)[0];
  const errorNote =
    errors?.value === 0
      ? "no 5xx in this range"
      : worst && total5xx && worst.errors >= total5xx / 2
        ? `most 5xx on ${worst.key}`
        : undefined;
  const p50 = last(values(line(series, "p50")));
  const p99 = last(values(line(series, "p99")));
  // CPU and memory now, from the same read as the sidebar's.
  const fleet = useFleetNow();
  const memory = fleet?.memory;
  const deploys = deployments && week(deployments, now);

  return (
    <StatGrid label="Fleet summary">
      <StatTile
        label="Requests"
        value={formatValue(perMin(requests?.value), "per_min")}
        delta={relative(requests?.value, requests?.previous, true)}
        note={`vs. previous ${range}`}
        spark={requests?.spark}
        tone="1"
      />
      <StatTile
        label="Error rate"
        value={formatValue(errors?.value, "percent")}
        delta={absolute(errors?.value, errors?.previous, "pt")}
        note={errorNote}
        spark={errors?.spark}
        tone="bad"
      />
      <StatTile
        label="p95 latency"
        value={formatValue(p95?.value, "ms")}
        delta={absolute(p95?.value, p95?.previous, "ms")}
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
        delta={relative(cpu?.value, cpu?.previous, null)}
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
