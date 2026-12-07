import { useCallback } from "react";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { useSearchParams } from "@/lib/navigation";
import { isRange, RANGES, type Range } from "./format";

// Kept in ?range= and changed with replaceState, which TanStack's history hears.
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

export const RangePicker = ({
  value,
  onChange
}: {
  value: Range;
  onChange: (range: Range) => void;
}) => {
  return (
    <Segmented role="group" aria-label="Time range">
      {RANGES.map((range) => (
        <button
          key={range}
          type="button"
          aria-pressed={range === value}
          onClick={() => onChange(range)}
          className={segmentClass()}
        >
          {range}
        </button>
      ))}
    </Segmented>
  );
};
