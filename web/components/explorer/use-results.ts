import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { queries } from "@/lib/api/queries";
import type { Filters } from "./filters";
import type { Row } from "./model";

// A run: the filters and the range it reads, in Unix seconds.
// relative is the preset's length when the range ends now; a custom range
// stays put. at is when it was asked for (in milliseconds): asking again is
// a new run, even over the same range.
export type Run = {
  filters: Filters;
  from: number;
  to: number;
  relative: number | null;
  at: number;
};

const PAGE = 100;

type Older = {
  key: string;
  rows: Row[];
  // The cursor for the next older page; null once the range's start is
  // reached, undefined while only the first page is in.
  cursor: string | null | undefined;
  oldest?: number;
  state: "idle" | "loading" | "failed";
};

// useResults reads a run's first page, then older pages as the table
// scrolls. A new run starts over.
export const useResults = (projectId: string, run: Run | null) => {
  const body = run
    ? { ...run.filters, from: run.from, to: run.to, limit: PAGE }
    : { source: "logs" as const, from: 0, to: 0, limit: PAGE };
  const asked = JSON.stringify(body);
  // The run's key takes in when it was asked for, so the same filters over
  // the same range, run again, starts over. The request itself is the same,
  // so the cache has its key already and is told to read again.
  const key = `${asked}\n${run?.at ?? 0}`;
  const first = useQuery({
    ...queries.runQuery(projectId, body),
    enabled: run !== null,
    refetchOnWindowFocus: false
  });
  const { refetch } = first;
  const last = useRef({ asked, key });
  useEffect(() => {
    const was = last.current;
    last.current = { asked, key };
    if (run !== null && was.asked === asked && was.key !== key) void refetch();
  }, [asked, key, run, refetch]);

  const fresh = (): Older => ({
    key,
    rows: [],
    cursor: undefined,
    state: "idle"
  });
  const [held, setOlder] = useState<Older>(fresh);
  const older = held.key === key ? held : fresh();
  // While the answer is being read again, the one on screen is the last
  // run's: nothing is added to it.
  const current =
    first.isPlaceholderData || first.isFetching ? undefined : first.data;
  const cursor = older.cursor === undefined ? current?.before : older.cursor;

  const client = useQueryClient();
  const now = useRef({ key, older, cursor, run, current });
  useEffect(() => {
    now.current = { key, older, cursor, run, current };
  });

  const loadOlder = useCallback(async () => {
    const {
      key: k,
      older: o,
      cursor: c,
      run: r,
      current: answer
    } = now.current;
    if (!r || !answer || !c || o.state === "loading") return;
    const update = (change: (o: Older) => Older) =>
      setOlder((x) =>
        x.key === k ? change(x) : k === now.current.key ? change({ ...o }) : x
      );
    update((x) => ({ ...x, state: "loading" }));
    try {
      const page = await client.fetchQuery({
        ...queries.runQuery(projectId, {
          ...r.filters,
          from: answer.from,
          to: answer.to,
          before: c,
          limit: PAGE,
          histogram: false
        }),
        gcTime: 0
      });
      update((x) => {
        const ids = new Set(
          [...answer.rows, ...x.rows].map((row) => String(row.id))
        );
        return {
          ...x,
          rows: [
            ...x.rows,
            ...page.rows.filter((row) => !ids.has(String(row.id)))
          ],
          cursor: page.before ?? null,
          oldest: page.oldest,
          state: "idle"
        };
      });
    } catch {
      update((x) => ({ ...x, state: "failed" }));
    }
  }, [client, projectId]);

  const rows = [...(first.data?.rows ?? []), ...older.rows];
  return {
    key,
    first,
    current,
    stale: first.isPlaceholderData || first.isRefetching,
    rows,
    answer: first.data,
    more: !!cursor,
    // The oldest time the range reaches, once its start is.
    oldest: current && !cursor ? (older.oldest ?? current.oldest) : undefined,
    olderState: older.state,
    loadOlder
  };
};
