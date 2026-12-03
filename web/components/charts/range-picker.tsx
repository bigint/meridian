"use client";

import { useSearchParams } from "next/navigation";
import { useCallback } from "react";
import { cx } from "@/lib/cx";
import { isRange, RANGES, type Range } from "./format";

export { RANGE_NOTE, RANGES, type Range } from "./format";

// useRange is the page's history range, kept in the URL as ?range= so a
// link or a reload shows the same one. The default leaves the URL bare.
// Changing it replaces the history entry rather than adding one, and the
// router follows (Next.js integrates replaceState with useSearchParams).
export const useRange = (
  defaultRange: Range = "24h"
): [Range, (range: Range) => void] => {
  const asked = useSearchParams().get("range");
  const range = isRange(asked) ? asked : defaultRange;
  const setRange = useCallback(
    (next: Range) => {
      const params = new URLSearchParams(window.location.search);
      if (next === defaultRange) params.delete("range");
      else params.set("range", next);
      const search = params.toString();
      window.history.replaceState(
        null,
        "",
        `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`
      );
    },
    [defaultRange]
  );
  return [range, setRange];
};

// The 1h to 30d switch above a page's tiles and charts.
export const RangePicker = ({
  value,
  onChange,
  className
}: {
  value: Range;
  onChange: (range: Range) => void;
  // Layout only: margin.
  className?: string;
}) => {
  return (
    // biome-ignore lint/a11y/useSemanticElements: a row of toggle buttons, not a form's fieldset
    <div
      className={cx(
        "inline-flex gap-0.5 rounded-lg border border-line bg-surface p-0.5",
        className
      )}
      role="group"
      aria-label="Time range"
    >
      {RANGES.map((range) => (
        <button
          key={range}
          type="button"
          aria-pressed={range === value}
          onClick={() => onChange(range)}
          className="inline-flex h-6.5 cursor-pointer items-center rounded-md border border-transparent bg-transparent px-2.5 text-control font-medium text-ink-muted hover:text-ink aria-pressed:border-line aria-pressed:bg-canvas aria-pressed:text-ink aria-pressed:shadow-xs"
        >
          {range}
        </button>
      ))}
    </div>
  );
};
