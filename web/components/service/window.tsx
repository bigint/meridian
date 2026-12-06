import { formatValue, RANGE_MS, type Range } from "@/components/charts/format";
import type { components } from "@/lib/api/schema";

// What each table a range warning names keeps, in words.
const TABLES: Record<string, string> = {
  http: "Requests",
  http_1m: "Request rollups",
  host_metrics: "Raw host metrics",
  container_metrics: "Raw container metrics",
  host_metrics_1m: "Host metrics",
  container_metrics_1m: "Container metrics",
  logs: "Logs"
};

// A span in words: "last 14 days", "last 6 hours".
const spanWords = (ms: number): string => {
  const hours = Math.round(ms / 3_600_000);
  if (hours < 48) return hours <= 1 ? "last hour" : `last ${hours} hours`;
  return `last ${Math.round(hours / 24)} days`;
};

export type Window = {
  // What the panel covers: the range asked for ("24h"), or the shorter
  // window the answer really covers ("last 14 days").
  label: string;
  shortened: boolean;
  // How long that is, in milliseconds.
  ms: number;
  // The answer's warnings, said in words, for a faint note.
  notes: string[];
};

// windowOf reads what a history answer really covers. An answer whose
// table keeps less than the range says so in its warnings (and moves its
// from); the panel is then labelled with the real window.
export const windowOf = (
  range: Range,
  answer:
    | {
        warnings: components["schemas"]["HistoryWarning"][];
        from?: number;
        to?: number;
      }
    | undefined
    | null
): Window => {
  let span = RANGE_MS[range];
  const notes: string[] = [];
  for (const w of answer?.warnings ?? []) {
    const { days, table } = w;
    if (w.code === "W_RANGE_SHORTENED" && days !== undefined) {
      span = Math.min(span, days * 86_400_000);
      notes.push(
        table
          ? `${TABLES[table] ?? table} are kept for ${days} ${days === 1 ? "day" : "days"}, so this covers the last ${days === 1 ? "day" : `${days} days`}.`
          : w.message
      );
    } else {
      notes.push(w.message);
    }
  }
  if (answer?.from != null && answer.to != null) {
    const covered = (answer.to - answer.from) * 1000;
    if (covered > 0 && covered < RANGE_MS[range] * 0.98) {
      span = Math.min(span, covered);
    }
  }
  const shortened = span < RANGE_MS[range] * 0.98;
  return {
    label: shortened ? spanWords(span) : range,
    shortened,
    ms: span,
    notes
  };
};

// Requests a minute, as every page says it. "avg/min" is a range's total
// divided by the minutes of the window it covers (the whole range, or what
// is kept of it), so a quiet start counts as quiet. "now" is the newest
// complete step's rate (see nowOf).
export const averagePerMinute = (
  total: number | null | undefined,
  window: Pick<Window, "ms">
): number | null => {
  return total == null ? null : total / Math.max(window.ms / 60_000, 1);
};

// avgNote is a requests tile's note: "avg/min · 523 in the 24h".
export const avgNote = (
  total: number | null | undefined,
  window: Pick<Window, "label">
): string => {
  return `avg/min · ${formatValue(total, "count")} in the ${window.label}`;
};

type Point = components["schemas"]["HistoryPoint"];

// nowOf is a line's value now: the newest complete step's, and only when
// that step ended recently (within a step, or 90 s for short steps, to
// allow for late reports). A line with nothing that recent has no "now",
// so a stopped or deleted service adds nothing to a "now" total. step is
// in seconds.
export const nowOf = (
  points: readonly Point[],
  step: number
): number | null => {
  const now = Date.now() / 1000;
  const recent = now - Math.max(step, 90);
  for (let i = points.length - 1; i >= 0; i--) {
    const t = points[i]?.[0];
    const v = points[i]?.[1];
    if (typeof t !== "number" || t + step > now) continue;
    if (t + step < recent) return null;
    if (typeof v === "number") return v;
  }
  return null;
};

// A faint line per warning; nothing when there are none.
export const WindowNote = ({
  window,
  className
}: {
  window: Pick<Window, "notes">;
  // Layout only: padding, margin.
  className?: string;
}) => {
  if (window.notes.length === 0) return null;
  return (
    <div className={className}>
      {window.notes.map((note) => (
        <p key={note} className="text-xs text-ink-faint">
          {note}
        </p>
      ))}
    </div>
  );
};
