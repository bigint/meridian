import { useState } from "react";
import { filtersKey } from "./filters";
import { rangeOf } from "./model";
import type { Run } from "./use-results";
import type { useView } from "./use-view";

export interface Ran {
  key: string;
  at: number;
}

export const useRun = (view: ReturnType<typeof useView>) => {
  const { filters, range } = view;
  const fkey = filtersKey(filters);
  const viewKey = `${fkey}\n${range}\n${view.from}\n${view.to}`;

  // A new view runs now.
  const [held, setRan] = useState<Ran>(() => ({
    key: viewKey,
    at: Date.now()
  }));
  let ran = held;
  if (ran.key !== viewKey) {
    ran = { key: viewKey, at: Date.now() };
    setRan(ran);
  }
  const at = Math.floor(ran.at / 1000);
  const preset = rangeOf(range);
  const run: Run =
    range === "custom" && view.from !== null && view.to !== null
      ? { filters, from: view.from, to: view.to, relative: null, at: ran.at }
      : {
          filters,
          from: at - preset.seconds,
          to: at,
          relative: preset.seconds,
          at: ran.at
        };
  return { fkey, viewKey, setRan, preset, run };
};
