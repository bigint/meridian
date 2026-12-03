"use client";

import { useSearchParams } from "next/navigation";
import { useCallback } from "react";

// The service the page is narrowed to, kept in the URL as ?service= (a
// service id) the way the range is. null means every service.
export const useServiceFilter = (): [
  number | null,
  (id: number | null) => void
] => {
  const asked = Number(useSearchParams().get("service"));
  const id = Number.isInteger(asked) && asked > 0 ? asked : null;
  const set = useCallback((next: number | null) => {
    const params = new URLSearchParams(window.location.search);
    if (next === null) params.delete("service");
    else params.set("service", String(next));
    const search = params.toString();
    window.history.replaceState(
      null,
      "",
      `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`
    );
  }, []);
  return [id, set];
};
