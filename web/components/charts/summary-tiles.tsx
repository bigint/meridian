import {
  averagePerMinute,
  avgNote,
  type Window
} from "@/components/service/window";
import { type ChartTone, errorTone, formatValue } from "./format";
import {
  change,
  type HistorySummary,
  type HistoryTile,
  tileOf
} from "./history";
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

const TONES: Record<Exclude<Key, "error_rate">, ChartTone> = {
  requests: "1",
  p95: "2",
  cpu: "1",
  memory: "3",
  egress: "2"
};

// A summary's tiles over the window it covers (see windowOf), each against
// the range before: requests (avg/min), error rate, p95, CPU, memory and
// egress, or the keys asked for. children are more tiles after them.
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
  // What the tiles sum up, for screen readers.
  label: string;
  children?: React.ReactNode;
}) => {
  const requests = tileOf(summary, "requests");
  // "the 24h before"; shortened, "the 14 days before".
  const prior = window.shortened
    ? window.label.replace(/^last /, "")
    : window.label;
  const before = (tile: HistoryTile) =>
    `${formatValue(tile.previous, tile.unit)} the ${prior} before`;
  const note = (tile: HistoryTile): string | undefined => {
    switch (tile.key) {
      case "requests":
        return avgNote(tile.value, window);
      case "error_rate":
        return requests?.value != null && tile.value != null
          ? `${formatValue(Math.round((requests.value * tile.value) / 100), "count")} 5xx responses`
          : undefined;
      case "p95":
        return before(tile);
      // CPU and memory are means over the range; the charts read now.
      case "cpu":
      case "memory":
        return `avg over the ${window.label} · ${before(tile)}`;
      case "egress":
        return "sent to clients";
    }
  };
  return (
    <StatGrid label={label}>
      {keys.map((key) => {
        const tile = tileOf(summary, key);
        if (!tile) return null;
        return (
          <StatTile
            key={key}
            label={LABELS[key]}
            value={
              key === "requests"
                ? formatValue(averagePerMinute(tile.value, window), "req/min")
                : formatValue(tile.value, tile.unit)
            }
            delta={change(tile)}
            spark={tile.spark}
            tone={key === "error_rate" ? errorTone(tile.value) : TONES[key]}
            note={note(tile)}
          />
        );
      })}
      {children}
    </StatGrid>
  );
};
