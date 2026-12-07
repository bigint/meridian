import type { ChartDeploy, ChartSeries } from "@/components/charts/chart";
import { formatValue } from "@/components/charts/format";
import {
  countOf,
  type HistorySeries,
  lineOf
} from "@/components/charts/history";
import { shortId } from "@/lib/uuid";

export const METRICS = [
  "requests",
  "errors_4xx",
  "errors_5xx",
  "error_rate",
  "p50",
  "p95",
  "p99",
  "cpu",
  "memory",
  "network_rx",
  "network_tx"
].join(",");

export const marks = (data: HistorySeries): ChartDeploy[] =>
  data.deploys.map((d) => ({
    at: d.at,
    label: `#${shortId(d.deployment_id)}`,
    deployment_id: d.deployment_id
  }));

// Each container one line, keyed by its group so a pick holds across metrics.
export const byReplica = (data: HistorySeries, metric: string): ChartSeries[] =>
  data.series
    .filter((s) => s.metric === metric && s.group && s.group !== "other")
    .map((s) => ({
      key: s.group ?? s.key,
      label: s.label,
      tone: "green",
      points: s.points
    }));

// The range's request counts, by status, for the card off the hover.
export const counts = (data: HistorySeries) => {
  const count = (key: string) =>
    countOf(lineOf(data, key)?.points ?? [], data.step);
  const all = count("requests");
  const e4 = count("errors_4xx");
  const e5 = count("errors_5xx");
  const ok = all == null ? null : all - (e4 ?? 0) - (e5 ?? 0);
  return {
    value: `${formatValue(all, "count")} total`,
    legend: {
      ok: formatValue(ok, "count"),
      errors_4xx: formatValue(e4, "count"),
      errors_5xx: formatValue(e5, "count")
    }
  };
};
