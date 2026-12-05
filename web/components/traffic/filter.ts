"use client";

import { useSearchParams } from "next/navigation";
import { useCallback } from "react";
import { asId } from "@/lib/uuid";

// The service the page is narrowed to, kept in the URL as ?service= (a
// service id) the way the range is. null means every service.
export const useServiceFilter = (): [
  string | null,
  (id: string | null) => void
] => {
  const id = asId(useSearchParams().get("service")) ?? null;
  const set = useCallback((next: string | null) => {
    const params = new URLSearchParams(window.location.search);
    if (next === null) params.delete("service");
    else params.set("service", next);
    const search = params.toString();
    window.history.replaceState(
      null,
      "",
      `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`
    );
  }, []);
  return [id, set];
};
