import { useCallback } from "react";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { useSearchParams } from "@/lib/navigation";
import { usePrefs } from "@/lib/prefs";
import { isRange, RANGES, type Range } from "./format";

const DEFAULT_RANGE: Range = "24h";

// The last pick is kept in this browser; a ?range= in the link wins over it.
// Changed with replaceState, which TanStack's history hears.
export const useRange = (): [Range, (range: Range) => void] => {
  const asked = useSearchParams().get("range");
  const saved = usePrefs((p) => p.chartRange);
  const setPref = usePrefs((p) => p.setPref);
  const range = isRange(asked) ? asked : saved;
  const setRange = useCallback(
    (next: Range) => {
      setPref("chartRange", next);
      const params = new URLSearchParams(window.location.search);
      if (next === DEFAULT_RANGE) params.delete("range");
      else params.set("range", next);
      const search = params.toString();
      window.history.replaceState(
        null,
        "",
        `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`
      );
    },
    [setPref]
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
