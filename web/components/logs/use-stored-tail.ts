import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo } from "react";
import { historyCode } from "@/components/charts/history-state";
import type { Filters } from "@/components/explorer/filters";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useTail } from "@/lib/logs/tail";
import type { Row, rowsOf } from "./model";

type Live = Pick<components["schemas"]["LogView"], "stream" | "grant">;

export type HistoryMode =
  | "none"
  | "loading"
  | "stored"
  | "unavailable"
  | "error";

export const PAGE = 500;

export const useStoredTail = ({
  view,
  history,
  make,
  range
}: {
  view: Live;
  history: { projectId: string; filters: Filters } | null;
  make: ReturnType<typeof rowsOf>;
  range: { from: number; to: number };
}) => {
  const projectId = history?.projectId ?? "";
  const filters: Filters = history?.filters ?? { source: "logs" };
  const body = { ...filters, from: range.from, limit: PAGE, histogram: false };
  const first = useQuery({
    ...queries.runQuery(projectId, { ...body, to: range.to }),
    enabled: history != null,
    staleTime: Infinity,
    refetchOnWindowFocus: false
  });
  const mode: HistoryMode = !history
    ? "none"
    : historyCode(first.error) === "unavailable"
      ? "unavailable"
      : first.error
        ? "error"
        : first.data
          ? "stored"
          : "loading";

  const pageOf = useCallback(
    (data: { rows: Record<string, unknown>[]; before?: string | null }) => ({
      rows: data.rows.map(make.stored).filter((row) => row !== null),
      before: data.before
    }),
    [make]
  );
  const firstPage = useMemo(
    () => (first.data ? pageOf(first.data) : undefined),
    [first.data, pageOf]
  );
  const client = useQueryClient();
  const tail = useTail<Row>({
    reset: "",
    first: firstPage,
    older: async (before) =>
      pageOf(
        await client.fetchQuery({
          ...queries.runQuery(projectId, { ...body, to: range.to, before }),
          staleTime: Infinity
        })
      ),
    view,
    parse: make.live,
    keyOf: (row) => row.id,
    atOf: (row) => row.key
  });
  return { mode, tail };
};
