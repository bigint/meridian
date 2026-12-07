import { useEffect, useState } from "react";
import { filtersKey } from "./filters";
import { rangeOf } from "./model";
import type { Run } from "./use-results";
import type { useView } from "./use-view";

export const useRun = (view: ReturnType<typeof useView>) => {
  const { filters, range } = view;
  const fkey = filtersKey(filters);
  const viewKey = `${fkey}\n${range}\n${view.from}\n${view.to}`;

  // Null until in the browser, so the server and first client render agree.
  const [ran, setRan] = useState<{ key: string; at: number } | null>(null);
  useEffect(() => {
    setRan((r) => (r?.key === viewKey ? r : { key: viewKey, at: Date.now() }));
  }, [viewKey]);
  const asked = ran?.key === viewKey ? ran.at : null;
  const at = asked === null ? null : Math.floor(asked / 1000);
  const preset = rangeOf(range);
  const run: Run | null =
    at === null || asked === null
      ? null
      : range === "custom" && view.from !== null && view.to !== null
        ? {
            filters,
            from: view.from,
            to: view.to,
            relative: null,
            at: asked
          }
        : {
            filters,
            from: at - preset.seconds,
            to: at,
            relative: preset.seconds,
            at: asked
          };
  return { fkey, viewKey, setRan, preset, run };
};
