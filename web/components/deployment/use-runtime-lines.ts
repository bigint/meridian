import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import type { Filters } from "@/components/explorer/filters";
import { isLevel, type Level, levelOf } from "@/components/logs/levels";
import type { Deployment } from "@/components/service/deployment";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import type { Batch } from "@/lib/logs/book";
import { useTail } from "@/lib/logs/tail";
import { lineIdentity, stamp } from "@/lib/logs/time";

type LogView = components["schemas"]["LogView"];

export type Span = "15m" | "1h" | "6h" | "24h" | "7d" | "30d";
export const SPANS: [Span, string, number][] = [
  ["15m", "15 min", 900],
  ["1h", "1 hour", 3600],
  ["6h", "6 hours", 6 * 3600],
  ["24h", "24 hours", 86_400],
  ["7d", "7 days", 7 * 86_400],
  ["30d", "30 days", 30 * 86_400]
];
const PAGE = 100;

export type Line = {
  id: string; // server, container and the line's identity: shared with its twin
  live: boolean;
  ts: string;
  ms: number;
  level: Level;
  message: string;
};

// The shortest span that reaches back to when the deployment was made.
const spanFor = (d: Deployment): Span => {
  const ago = (Date.now() - Date.parse(d.created_at)) / 1000;
  return SPANS.find(([, , s]) => s >= ago)?.[0] ?? "30d";
};

const windowOf = (span: Span): { from: number; to: number } => {
  const seconds = SPANS.find(([s]) => s === span)?.[2] ?? 3600;
  const to = Math.ceil(Date.now() / 1000) + 1;
  return { from: to - seconds, to };
};

// A deployment's runtime lines, newest first: its stored rows over a span
// (filters), older pages as the reader scrolls, and while it runs, its
// containers' lines live on top (live).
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
  const [span, setSpan] = useState<Span>(() => spanFor(d));
  // The window opens with the page and stays until Refresh or another span,
  // so neither a refocus nor the page's refresh shifts the pages read.
  const [pageWindow, setPageWindow] = useState(() => ({
    ...windowOf(spanFor(d)),
    generation: 0
  }));
  const pick = (next: Span) => {
    setSpan(next);
    setPageWindow((w) => ({ ...windowOf(next), generation: w.generation + 1 }));
  };
  const refresh = () => pick(span);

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
  // Newest first, as the table shows them.
  const lines = useMemo(() => tail.rows.toReversed(), [tail.rows]);

  const total = first.data
    ? first.data.histogram.buckets.reduce(
        (n, b) => n + Object.values(b.counts).reduce((a, c) => a + c, 0),
        0
      )
    : null;

  return { span, pick, refresh, first, lines, total, tail };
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
