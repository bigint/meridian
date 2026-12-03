"use client";

import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { formatValue, RANGE_MS, type Range } from "@/components/charts/format";
import { HistoryState } from "@/components/charts/history-state";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import type { Tone } from "@/components/ui/tone";
import { ApiError, isStatus } from "@/lib/api/client";
import { type QueryResult, queries } from "@/lib/api/queries";
import { Panel } from "./panel";
import { windowLabel } from "./series";

const PAGE = 50;

type Row = QueryResult["rows"][number];

export function statusTone(status: number): Tone {
  if (status >= 500) return "bad";
  if (status >= 400) return "warn";
  if (status >= 300) return "mute";
  return "ok";
}

// A page is read once for the window the person opened, so the page's live
// refresh (which invalidates the "history" keys) leaves it alone. Refresh
// reads it again under a new generation.
function pinned<T extends { queryKey: readonly unknown[] }>(
  options: T,
  generation: number
) {
  return {
    ...options,
    queryKey: ["traffic-stored", generation, ...options.queryKey.slice(2)],
    staleTime: Number.POSITIVE_INFINITY,
    refetchOnWindowFocus: false
  };
}

const text = (v: unknown) => (typeof v === "string" ? v : "");
const num = (v: unknown) => (typeof v === "number" ? v : 0);

// "Dec 03 14:12:27" in UTC, from an RFC 3339 time.
function stamp(ts: unknown): string {
  const d = new Date(text(ts));
  if (Number.isNaN(d.getTime())) return "";
  const month = d.toLocaleString("en", { month: "short", timeZone: "UTC" });
  return `${month} ${String(d.getUTCDate()).padStart(2, "0")} ${d.toISOString().slice(11, 19)}`;
}

// Rows with their keys: two identical rows share an id, so repeats count up.
function keyed(rows: Row[]): [string, Row][] {
  const seen = new Map<string, number>();
  return rows.map((r) => {
    const id = text(r.id);
    const n = seen.get(id) ?? 0;
    seen.set(id, n + 1);
    return [`${id}:${n}`, r];
  });
}

// A 422's own sentence ({code, message}), for a query the page built wrong
// or a range nothing is kept for.
function queryProblem(error: unknown): string | null {
  if (!isStatus(error, 422) || !(error instanceof ApiError)) return null;
  const body = error.body as { message?: unknown } | undefined;
  return typeof body?.message === "string" ? body.message : error.message;
}

// One page of stored requests, read from `before` (the newest when absent).
function Page({
  serviceId,
  from,
  to,
  before,
  first,
  generation,
  loaded,
  onOlder
}: {
  serviceId: number | null;
  from: number;
  to: number;
  before: string | undefined;
  first: boolean;
  generation: number;
  // The cursors of the pages already shown.
  loaded: readonly string[];
  onOlder: (cursor: string) => void;
}) {
  const read = useQuery(
    pinned(
      queries.runQuery(null, {
        query: serviceId ? `http{service=${serviceId}}` : "http",
        from,
        to,
        before,
        limit: PAGE
      }),
      generation
    )
  );
  const problem = queryProblem(read.error);
  if (problem) {
    return (
      <tbody>
        <tr>
          <td colSpan={5} className="text-bad" role="alert">
            {problem}
          </td>
        </tr>
      </tbody>
    );
  }
  const result = read.data;
  if (!result) {
    // Loading, history off or unavailable, or a failed read.
    return (
      <tbody>
        <tr>
          <td colSpan={5}>
            <HistoryState query={read}>{null}</HistoryState>
          </td>
        </tr>
      </tbody>
    );
  }
  return (
    <tbody>
      {first && result.rows.length === 0 && (
        <EmptyRow columns={5}>No stored requests in this range.</EmptyRow>
      )}
      {keyed(result.rows).map(([key, r]) => (
        <tr key={key}>
          <td className="font-mono whitespace-nowrap">{stamp(r.ts)}</td>
          <td className="font-mono">
            {text(r.method)} {text(r.host)}
            {text(r.path)}
            {text(r.query) !== "" && `?${text(r.query)}`}
          </td>
          <td>{text(r.service)}</td>
          <td className="text-end">
            <Badge tone={statusTone(num(r.status))} mono>
              {num(r.status)}
            </Badge>
          </td>
          <td className="text-end">
            {formatValue(num(r.duration_us) / 1000, "ms")}
          </td>
        </tr>
      ))}
      {result.before && !loaded.includes(result.before) && (
        <tr>
          <td colSpan={5} className="text-center">
            <Button
              type="button"
              size="small"
              onClick={() => onOlder(result.before as string)}
            >
              Older requests
            </Button>
          </td>
        </tr>
      )}
    </tbody>
  );
}

// The stored-requests table: the newest requests Torii kept in the range,
// with older pages on request. A page's rows are read once its newer
// neighbour says there are more.
export function StoredRequests({
  serviceId,
  range
}: {
  serviceId: number | null;
  range: Range;
}) {
  // The window opens when the view does (the parent keys this on the range
  // and the service) and stays until Refresh, so a poll never re-reads it.
  const [frame, setFrame] = useState(() => {
    const now = Math.floor(Date.now() / 1000);
    return { from: now - RANGE_MS[range] / 1000, to: now, generation: 0 };
  });
  // The cursors of the pages shown after the first.
  const [cursors, setCursors] = useState<string[]>([]);
  const probe = useQuery(
    pinned(
      queries.runQuery(null, {
        query: serviceId ? `http{service=${serviceId}}` : "http",
        from: frame.from,
        to: frame.to,
        limit: PAGE
      }),
      frame.generation
    )
  );
  const pages: (string | undefined)[] = [undefined, ...cursors];
  return (
    <Panel
      title="Stored requests"
      note={`newest first · ${windowLabel(range, probe.data?.warnings)}`}
      warnings={probe.data?.warnings}
    >
      <div className="flex justify-end">
        <Button
          type="button"
          size="small"
          onClick={() => {
            const now = Math.floor(Date.now() / 1000);
            setCursors([]);
            setFrame((w) => ({
              from: now - RANGE_MS[range] / 1000,
              to: now,
              generation: w.generation + 1
            }));
          }}
        >
          Refresh
        </Button>
      </div>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th>Time (UTC)</th>
              <th>Request</th>
              <th>Service</th>
              <th className="text-end">Status</th>
              <th className="text-end">Duration</th>
            </tr>
          </thead>
          {pages.map((before, i) => (
            <Page
              key={before ?? "newest"}
              serviceId={serviceId}
              from={frame.from}
              to={frame.to}
              before={before}
              first={i === 0}
              generation={frame.generation}
              loaded={cursors}
              onOlder={(cursor) =>
                setCursors((c) => (c.includes(cursor) ? c : [...c, cursor]))
              }
            />
          ))}
        </Table>
      </TableWrap>
    </Panel>
  );
}
