import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useTail } from "@/lib/logs/tail";
import { parseRequest, type Request, storedRequest } from "./requests";

type TrafficView = components["schemas"]["TrafficView"];

const PAGE = 100;

export const useRequests = ({ view }: { view: TrafficView | undefined }) => {
  const client = useQueryClient();
  const [refused, setRefused] = useState<ReadonlySet<string>>(new Set());
  // From the start: the API reads back only as far as it keeps.
  const [body] = useState(() => ({
    source: "http" as const,
    from: 0,
    to: Math.floor(Date.now() / 1000) + 1,
    limit: PAGE,
    histogram: false
  }));
  const first = useQuery({
    ...queries.runQuery(null, body),
    staleTime: Number.POSITIVE_INFINITY,
    refetchOnWindowFocus: false
  });
  const firstPage = useMemo(
    () =>
      first.data
        ? {
            rows: first.data.rows.map(storedRequest),
            before: first.data.before
          }
        : undefined,
    [first.data]
  );
  const tail = useTail<Request>({
    reset: "",
    first: firstPage,
    older: async (before) => {
      const page = await client.fetchQuery({
        ...queries.runQuery(null, { ...body, before }),
        staleTime: 0,
        gcTime: 0
      });
      return { rows: page.rows.map(storedRequest), before: page.before };
    },
    view: view && view.sources.length > 0 ? view : null,
    parse: (batch) => {
      const source = view?.sources.find((s) => s.id === batch.source);
      if (!source) return [];
      if (batch.refused) setRefused((s) => new Set(s).add(source.server));
      return (batch.lines ?? [])
        .map((line) => parseRequest(line, source.server))
        .filter((r) => r !== null);
    },
    keyOf: (r) => r.key,
    atOf: (r) => r.at
  });
  const rows = useMemo(() => tail.rows.toReversed(), [tail.rows]);
  return { rows, first, refused, tail };
};
