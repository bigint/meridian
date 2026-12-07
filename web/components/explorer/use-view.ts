import { useSearchParams } from "@/lib/navigation";
import { usePrefs } from "@/lib/prefs";
import { type Filters, filtersFrom, writeFilters } from "./filters";
import {
  DEFAULT_RANGE,
  fromParam,
  isRangeKey,
  type RangeKey,
  toParam
} from "./model";

// A picked range is kept in this browser; a ?range= in the link wins over it.
export const useView = () => {
  const params = useSearchParams();
  const saved = usePrefs((p) => p.explorerRange);
  const filters = filtersFrom(new URLSearchParams(params.toString()));
  const from = fromParam(params.get("from"));
  const to = fromParam(params.get("to"));
  const asked = params.get("range");
  const custom = from !== null && to !== null && from < to;
  const range: RangeKey = custom
    ? "custom"
    : isRangeKey(asked) && asked !== "custom"
      ? asked
      : saved;
  return {
    filters,
    range,
    from: custom ? from : null,
    to: custom ? to : null
  };
};

export const writeView = (
  next: { filters?: Filters; range?: RangeKey; from?: number; to?: number },
  push: boolean
) => {
  const params = new URLSearchParams(window.location.search);
  if (next.filters) writeFilters(params, next.filters);
  if (next.range !== undefined) {
    if (next.range !== "custom") {
      usePrefs.getState().setPref("explorerRange", next.range);
    }
    params.delete("from");
    params.delete("to");
    if (next.range === DEFAULT_RANGE) params.delete("range");
    else params.set("range", next.range);
    if (
      next.range === "custom" &&
      next.from !== undefined &&
      next.to !== undefined
    ) {
      params.set("from", toParam(next.from));
      params.set("to", toParam(next.to));
    }
  }
  const search = params.toString();
  const url = `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`;
  if (push) window.history.pushState(null, "", url);
  else window.history.replaceState(null, "", url);
};
