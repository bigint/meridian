import { averagePerMinute, type Window } from "@/components/service/window";
import type { HistorySummary, HistoryTile } from "@/lib/api/types";
import { formatValue } from "./format";
import { change, tileOf } from "./history";
import { StatGrid, StatTile } from "./stat-tile";

type Key = HistoryTile["key"];

const KEYS: Key[] = [
  "requests",
  "error_rate",
  "p95",
  "cpu",
  "memory",
  "egress"
];

const LABELS: Record<Key, string> = {
  requests: "Requests",
  error_rate: "Error rate",
  p95: "p95 latency",
  cpu: "CPU",
  memory: "Memory",
  egress: "Egress"
};

// Each tile's figures.
const summaryRows = (summary: HistorySummary, window: Window, keys: Key[]) => {
  return keys.flatMap((key) => {
    const tile = tileOf(summary, key);
    if (!tile) return [];
    return [
      {
        key,
        label: LABELS[key],
        value:
          key === "requests"
            ? formatValue(averagePerMinute(tile.value, window), "req/min")
            : formatValue(tile.value, tile.unit),
        delta: change(tile)
      }
    ];
  });
};

export const SummaryTiles = ({
  summary,
  window,
  keys = KEYS,
  label,
  children
}: {
  summary: HistorySummary;
  window: Window;
  keys?: Key[];
  label: string;
  children?: React.ReactNode;
}) => {
  return (
    <StatGrid label={label}>
      {summaryRows(summary, window, keys).map((row) => (
        <StatTile
          key={row.key}
          label={row.label}
          value={row.value}
          delta={row.delta}
        />
      ))}
      {children}
    </StatGrid>
  );
};
