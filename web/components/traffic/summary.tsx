"use client";

import type { UseQueryResult } from "@tanstack/react-query";
import {
  type Delta,
  deltaOf,
  errorTone,
  formatValue,
  type Range,
  type Unit
} from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import {
  averagePerMinute,
  avgNote,
  windowOf
} from "@/components/service/window";
import type { components } from "@/lib/api/schema";

type Summary = components["schemas"]["HistorySummary"];
type Tile = Summary["tiles"][number];

const SHOWN = ["requests", "error_rate", "p95", "egress"] as const;

const LABELS: Record<(typeof SHOWN)[number], string> = {
  requests: "Requests",
  error_rate: "Error rate",
  p95: "p95 latency",
  egress: "Data sent"
};

const UNITS: Record<(typeof SHOWN)[number], Unit> = {
  requests: "per_min",
  error_rate: "percent",
  p95: "ms",
  egress: "bytes"
};

// The change against the range before: points for a rate, a share of the
// previous figure for the rest. More traffic or data sent is neither good
// nor bad; more errors or a slower p95 is bad.
const delta = (tile: Tile): Delta | undefined => {
  if (tile.key === "error_rate") {
    return deltaOf(tile.value, tile.previous, {
      unit: "percent",
      better: "down"
    });
  }
  return deltaOf(tile.value, tile.previous, {
    unit: UNITS[tile.key as (typeof SHOWN)[number]] ?? "count",
    better: tile.key === "p95" ? "down" : "none",
    relative: true
  });
};

export const Tiles = ({
  read,
  range
}: {
  read: UseQueryResult<Summary>;
  range: Range;
}) => {
  return (
    <HistoryState query={read}>
      {(summary) => {
        // What the totals cover: the range, or what is kept of it.
        const window = windowOf(range, summary);
        return (
          <StatGrid label="Traffic summary">
            {SHOWN.map((key) => {
              const tile = summary.tiles.find((t) => t.key === key);
              if (!tile) return null;
              // Requests read as the range's average a minute, as on every
              // page; the total is the note.
              const note =
                key === "requests"
                  ? avgNote(tile.value, window)
                  : key === "egress" && tile.value != null
                    ? `${formatValue((tile.value * 1000) / window.ms, "bytes_per_s")} on average`
                    : undefined;
              return (
                <StatTile
                  key={key}
                  label={LABELS[key]}
                  value={
                    key === "requests"
                      ? formatValue(
                          averagePerMinute(tile.value, window),
                          "per_min"
                        )
                      : formatValue(tile.value, UNITS[key])
                  }
                  delta={delta(tile)}
                  spark={tile.spark}
                  tone={key === "error_rate" ? errorTone(tile.value) : "1"}
                  note={note}
                />
              );
            })}
          </StatGrid>
        );
      }}
    </HistoryState>
  );
};
