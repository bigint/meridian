"use client";

import { Fragment, memo } from "react";
import { cx } from "@/lib/cx";
import { markRuns, matchRanges } from "@/lib/logs/highlight";
import { selecting } from "@/lib/selecting";
import { clockMs } from "@/lib/time";
import type { Row } from "./model";

// One row: its time, its container, its stream and the line. Clicking a
// JSON line opens it to its fields; nothing else in the row does.
// Memoized: new lines draw only themselves.
export const LogLine = memo(
  ({
    row,
    query,
    multi,
    open,
    onToggle
  }: {
    row: Row;
    query: string;
    multi: boolean;
    open: boolean;
    onToggle: (id: number) => void;
  }) => {
    const tone =
      row.notice != null
        ? notices[row.notice]
        : row.level === "error"
          ? "text-bad"
          : row.level === "warn"
            ? "text-warn"
            : "text-ink";
    return (
      <>
        <div
          className={cx(
            "flex gap-3 px-3.5 hover:bg-raised",
            row.level === "error" && !row.notice && "bg-bad-soft"
          )}
        >
          <time
            className="shrink-0 text-ink-faint tabular-nums select-none"
            dateTime={row.ts || undefined}
            data-tooltip={row.ts || undefined}
          >
            {clockMs(row.key)}
          </time>
          {multi && !row.all && (
            <span
              className="max-w-40 shrink-0 self-start truncate rounded-sm bg-(--tone)/14 px-1.5 text-(--tone) select-none"
              data-tone={row.origin.tone}
              data-tooltip={row.origin.title}
            >
              {row.origin.label}
            </span>
          )}
          <span className="w-12 shrink-0 text-ink-faint select-none">
            {row.stream === "err" ? "stderr" : row.stream ? "stdout" : ""}
          </span>
          {row.fields ? (
            <button
              type="button"
              className={cx(
                line,
                "cursor-pointer border-0 bg-transparent p-0 text-start hover:underline",
                tone
              )}
              aria-expanded={open}
              onClick={() => {
                if (!selecting()) onToggle(row.id);
              }}
            >
              <Text row={row} query={query} />
            </button>
          ) : (
            <span className={cx(line, tone)}>
              <Text row={row} query={query} />
            </span>
          )}
        </div>
        {row.fields && open && (
          <dl className="mt-0.5 me-3.5 mb-1.5 ms-36 grid grid-cols-facts gap-x-4 gap-y-0.5 rounded-e-md border-s-2 border-line-strong bg-surface px-3 py-2 terms:text-ink-muted defs:min-w-0 defs:wrap-anywhere defs:text-ink">
            {row.fields.map(([key, value]) => (
              <Fragment key={key}>
                <dt>{key}</dt>
                <dd>{value}</dd>
              </Fragment>
            ))}
          </dl>
        )}
      </>
    );
  }
);

// The line's own column: as wide as the row lets it be.
const line =
  "min-w-0 flex-1 whitespace-pre group-data-wrap:wrap-anywhere group-data-wrap:whitespace-pre-wrap";

// What the viewer says itself is quieter than the container's own lines.
const notices: Record<NonNullable<Row["notice"]>, string> = {
  off: "font-sans text-xs text-warn italic",
  refused: "font-sans text-xs text-warn italic",
  dropped: "font-sans text-xs text-ink-muted italic",
  ended: "font-sans text-xs text-ink-muted italic"
};

// The line's runs, the filter's matches marked. Text only ever reaches the
// page as React text, never as markup.
const Text = ({ row, query }: { row: Row; query: string }) => {
  const ranges = query ? matchRanges(row.lower, query) : [];
  const { segments } = row;
  const only = segments.length === 1 ? segments[0] : undefined;
  if (!ranges.length && only && !only.classes.length) return only.text;
  return markRuns(segments, ranges).map((run, i) => {
    const parts = run.parts.map((part, j) =>
      part.mark ? (
        // biome-ignore lint/suspicious/noArrayIndexKey: a line's runs are fixed once parsed
        <mark key={j} className="rounded-xs text-inherit">
          {part.text}
        </mark>
      ) : (
        part.text
      )
    );
    // biome-ignore lint/suspicious/noArrayIndexKey: a line's runs are fixed once parsed
    if (!run.classes.length) return <Fragment key={i}>{parts}</Fragment>;
    const ansi = run.classes.find((c) => /^ansi-\d+$/.test(c));
    return (
      <span
        // biome-ignore lint/suspicious/noArrayIndexKey: a line's runs are fixed once parsed
        key={i}
        className={runClass(run.classes)}
        data-ansi={ansi?.slice("ansi-".length)}
      >
        {parts}
      </span>
    );
  });
};

// A run's classes (lib/logs/ansi.ts and structured.ts name them) as
// utilities, as the live viewer draws them.
const SEGMENT: Record<string, string> = {
  "json-level":
    "me-0.5 inline-block min-w-9 rounded-sm px-1 text-center font-semibold",
  "json-level--bad": "bg-bad-soft text-bad",
  "json-level--warn": "bg-warn-soft text-warn",
  "json-level--info": "bg-info-soft text-info",
  "json-level--ok": "bg-ok-soft text-ok",
  "json-level--quiet": "bg-raised text-ink-muted",
  "json-message": "font-medium text-ink",
  "json-key": "text-ink-faint",
  "json-value": "text-ink-muted",
  "json-value--warn": "text-warn",
  "json-value--bad": "text-bad",
  "json-more": "text-ink-faint italic",
  "ansi-bold": "font-bold",
  "ansi-dim": "opacity-60",
  "ansi-italic": "italic",
  "ansi-underline": "underline"
};

const runClass = (classes: readonly string[]): string => {
  const toned = classes.some((c) => c.startsWith("json-value--"));
  return cx(
    ...classes.map((c) => (toned && c === "json-value" ? null : SEGMENT[c]))
  );
};
