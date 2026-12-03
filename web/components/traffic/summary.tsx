"use client";

import type { UseQueryResult } from "@tanstack/react-query";
import {
  formatValue,
  RANGE_MS,
  type Range,
  type Unit
} from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import {
  type DeltaTone,
  StatGrid,
  StatTile
} from "@/components/charts/stat-tile";
import {
  averagePerMinute,
  avgNote,
  windowOf
} from "@/components/service/window";
import type { components } from "@/lib/api/schema";
import { shortenedMessages } from "./series";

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

// The change against the range before: points for a rate, a percentage for
// the rest. Nothing when there is nothing to compare with.
const delta = (tile: Tile): { text: string; tone: DeltaTone } | undefined => {
  const { value, previous } = tile;
  if (value == null || previous == null) return undefined;
  const diff = value - previous;
  // Flat when the change rounds to nothing in the text shown.
  const flat = (shown: number): boolean =>
    Number(Math.abs(shown).toFixed(Math.abs(shown) < 10 ? 1 : 0)) === 0;
  const tone = (worse: boolean, shown: number): DeltaTone =>
    flat(shown) ? "flat" : worse ? "bad" : "good";
  if (tile.key === "error_rate") {
    const sign = diff < 0 ? "−" : "+";
    return {
      text: `${sign}${Math.abs(diff).toFixed(Math.abs(diff) < 10 ? 1 : 0)} pt`,
      tone: tone(diff > 0, diff)
    };
  }
  if (previous === 0) return undefined;
  const pct = (diff / previous) * 100;
  const sign = pct < 0 ? "−" : "+";
  return {
    text: `${sign}${Math.abs(pct).toFixed(Math.abs(pct) < 10 ? 1 : 0)}%`,
    // More traffic is neither good nor bad; slower is bad.
    tone: tile.key === "p95" ? tone(diff > 0, pct) : "flat"
  };
};

// How long the tiles' totals cover: the range asked, or the days the answer
// says are kept when it was shortened. null when a warning can't be read.
const windowMs = (range: Range, warnings: readonly string[]): number | null => {
  const messages = shortenedMessages(warnings);
  if (messages.length === 0) return RANGE_MS[range];
  const days = messages
    .map((m) => /kept for (\d+) days?/.exec(m)?.[1])
    .filter((d): d is string => d !== undefined)
    .map(Number);
  if (days.length !== messages.length) return null;
  return Math.min(RANGE_MS[range], Math.min(...days) * 86_400_000);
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
      {(summary) => (
        <StatGrid label="Traffic summary">
          {SHOWN.map((key) => {
            const tile = summary.tiles.find((t) => t.key === key);
            if (!tile) return null;
            const span = windowMs(range, summary.warnings);
            // Requests read as the range's average a minute, as on every
            // page; the total is the note.
            const window = windowOf(range, summary);
            const note =
              key === "requests"
                ? avgNote(tile.value, window)
                : tile.value == null || span === null
                  ? undefined
                  : key === "egress"
                    ? `${formatValue((tile.value * 1000) / span, "bytes_per_s")} on average`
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
                tone={key === "error_rate" ? "bad" : "1"}
                note={note}
              />
            );
          })}
        </StatGrid>
      )}
    </HistoryState>
  );
};
