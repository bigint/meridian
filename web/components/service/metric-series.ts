import type { ChartDeploy } from "@/components/charts/chart";
import type { HistorySeries } from "@/components/charts/history";
import { shortId } from "@/lib/uuid";

// Every metric the charts draw, in one read.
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
  "network_tx",
  "disk_read",
  "disk_write"
].join(",");

// A deploy marker, tagged with its number: "#42".
export const marks = (data: HistorySeries): ChartDeploy[] =>
  data.deploys.map((d) => ({
    at: d.at,
    label: `#${shortId(d.deployment_id)}`,
    deployment_id: d.deployment_id
  }));
