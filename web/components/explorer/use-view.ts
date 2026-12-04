"use client";

import { useSearchParams } from "next/navigation";
import {
  DEFAULT_RANGE,
  fromParam,
  isRangeKey,
  type RangeKey,
  toParam
} from "./model";

// The URL keeps the view: ?q= the query, ?range= a preset (15 min when
// absent), or ?from= and ?to= a custom range.
export const useView = () => {
  const params = useSearchParams();
  const q = params.get("q") ?? "";
  const from = fromParam(params.get("from"));
  const to = fromParam(params.get("to"));
  const asked = params.get("range");
  const custom = from !== null && to !== null && from < to;
  const range: RangeKey = custom
    ? "custom"
    : isRangeKey(asked) && asked !== "custom"
      ? asked
      : DEFAULT_RANGE;
  return { q, range, from: custom ? from : null, to: custom ? to : null };
};

// writeView moves the URL to a new view: as a step Back undoes (push), or
// in place.
export const writeView = (
  next: { q?: string; range?: RangeKey; from?: number; to?: number },
  push: boolean
) => {
  const params = new URLSearchParams(window.location.search);
  if (next.q !== undefined) {
    if (next.q.trim() === "") params.delete("q");
    else params.set("q", next.q);
  }
  if (next.range !== undefined) {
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
