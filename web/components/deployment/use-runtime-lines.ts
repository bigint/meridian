import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import type { Filters } from "@/components/explorer/filters";
import { isLevel, type Level, levelOf } from "@/components/logs/levels";
import type { Deployment } from "@/components/service/deployment";
import { queries } from "@/lib/api/queries";
import type { LogView } from "@/lib/api/types";
import type { Batch } from "@/lib/logs/book";
import { useTail } from "@/lib/logs/tail";
import { lineIdentity, stamp } from "@/lib/logs/time";

const PAGE = 100;

export type Line = {
  id: string;
  live: boolean;
  ts: string;
  ms: number;
  level: Level;
  message: string;
};

// Still running or on its way: its life runs up to now.
const ongoing = (d: Deployment): boolean =>
  d.status === "active" ||
  d.status === "queued" ||
  d.status === "building" ||
  d.status === "deploying";

// The deployment's own life: from its start to when it was replaced, removed or failed.
const windowOf = (d: Deployment): { from: number; to: number } => {
  const from = Math.floor(Date.parse(d.created_at) / 1000);
  const end = ongoing(d) ? null : Date.parse(d.finished_at ?? "");
  const to =
    Math.ceil((end && Number.isFinite(end) ? end : Date.now()) / 1000) + 1;
  return { from, to: Math.max(to, from + 1) };
};

export const useRuntimeLines = ({
  d,
  projectId,
  filters,
  live
}: {
  d: Deployment;
  projectId: string;
  filters: Filters;
  live: LogView | null;
}) => {
  // Fixed until Refresh, so a refocus or refresh doesn't shift the pages.
  const [pageWindow, setPageWindow] = useState(() => ({
    ...windowOf(d),
    generation: 0
  }));
  const refresh = () =>
    setPageWindow((w) => ({ ...windowOf(d), generation: w.generation + 1 }));

  const body = {
    ...filters,
    from: pageWindow.from,
    to: pageWindow.to,
    limit: PAGE
  };
  const first = useQuery({
    ...queries.runQuery(projectId, body),
    queryKey: [
      "deployment-logs",
      String(pageWindow.generation),
      projectId,
      body
    ],
    staleTime: Number.POSITIVE_INFINITY,
    refetchOnWindowFocus: false
  });
  const firstPage = useMemo(
    () =>
      first.data && !first.isPlaceholderData
        ? {
            rows: first.data.rows.map(lineOf).filter(isLine),
            before: first.data.before
          }
        : undefined,
    [first.data, first.isPlaceholderData]
  );

  const sources = new Map(live?.sources.map((s) => [s.id, s]) ?? []);
  const client = useQueryClient();
  const tail = useTail<Line>({
    reset: String(pageWindow.generation),
    first: firstPage,
    older: async (before) => {
      const page = await client.fetchQuery({
        ...queries.runQuery(projectId, { ...body, before, histogram: false }),
        staleTime: Number.POSITIVE_INFINITY
      });
      return {
        rows: page.rows.map(lineOf).filter(isLine),
        before: page.before
      };
    },
    view: live,
    parse: (batch: Batch) => {
      const source = sources.get(batch.source);
      if (!source) return [];
      const replica = source.container_id.slice(0, 12);
      return (batch.lines ?? []).map((raw) => {
        const at = stamp(raw.t);
        return {
          id: `${source.server}|${replica}|${lineIdentity(at?.exact ?? raw.t, raw.m)}`,
          live: true,
          ts: raw.t,
          ms: at?.key ?? Date.now(),
          level: levelOf(raw.m, raw.s === "err" ? "err" : "out"),
          message: raw.m
        };
      });
    },
    keyOf: (l) => l.id,
    atOf: (l) => l.ms
  });
  const lines = useMemo(() => tail.rows.toReversed(), [tail.rows]);

  const total = first.data
    ? first.data.histogram.buckets.reduce(
        (n, b) => n + Object.values(b.counts).reduce((a, c) => a + c, 0),
        0
      )
    : null;

  return {
    refresh,
    first,
    lines,
    total,
    tail,
    from: pageWindow.from,
    to: pageWindow.to,
    ongoing: ongoing(d)
  };
};

const lineOf = (raw: Record<string, unknown>): Line | null => {
  const ts = typeof raw.ts === "string" ? raw.ts : "";
  const at = stamp(ts);
  if (!at) return null;
  const server = typeof raw.server === "string" ? raw.server : "";
  const replica = typeof raw.replica === "string" ? raw.replica : "";
  const message = typeof raw.message === "string" ? raw.message : "";
  const stream = raw.stream === "stderr" ? "err" : "out";
  return {
    id: `${server}|${replica}|${lineIdentity(at.exact, message)}`,
    live: false,
    ts,
    ms: at.key,
    level: isLevel(raw.level) ? raw.level : levelOf(message, stream),
    message
  };
};

const isLine = (l: Line | null): l is Line => l != null;
