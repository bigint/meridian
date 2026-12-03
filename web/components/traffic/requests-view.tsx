"use client";

import { useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useCallback, useEffect, useRef, useState } from "react";
import { formatValue, RANGE_MS, type Range } from "@/components/charts/format";
import { historyCode } from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { Badge, Section, SectionHeader, SectionTitle } from "@/components/page";
import { Button } from "@/components/ui/button";
import { LivePill, type LiveTone } from "@/components/ui/live-pill";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import { ApiError, isStatus } from "@/lib/api/client";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useLive } from "@/lib/use-live";
import {
  CLASSES,
  type Class,
  classOf,
  clock,
  type Incoming,
  KEEP,
  mergeRequests,
  parseRequest,
  type Request,
  statusTone,
  storedRequest
} from "./requests";
import { shortenedMessages } from "./series";

type LogView = components["schemas"]["LogView"];
type LiveStatus = ReturnType<typeof useLive>;

// Stored rows a page.
const PAGE = 100;

type Batch = {
  source: number;
  lines?: { t: string; s: string; m: string }[];
  off?: boolean;
  refused?: string;
};

// Where the next stored page starts: older than a cursor, or before a time
// (Unix seconds). null once the pages reach the range's start.
type Next = { before?: string; to: number } | null;

// What reading stored requests last said.
type Stored = {
  next: Next;
  loading: boolean;
  // The first page has been asked for.
  started: boolean;
  error: unknown;
  warnings: string[];
};

// The live stream, when the page has a grant for it. It draws nothing.
const LiveFeed = ({
  view,
  onBatch,
  onStatus
}: {
  view: LogView;
  onBatch: (batch: Batch) => void;
  onStatus: (status: LiveStatus) => void;
}) => {
  const status = useLive({ stream: view.stream, grant: view.grant }, (data) =>
    onBatch(data as Batch)
  );
  useEffect(() => onStatus(status), [status, onStatus]);
  return null;
};

// A 422's own sentence, for a range nothing is kept for.
const problemOf = (error: unknown): string | null => {
  if (!isStatus(error, 422) || !(error instanceof ApiError)) return null;
  const body = error.body as { message?: unknown } | undefined;
  return typeof body?.message === "string" ? body.message : error.message;
};

// Requests: one list, newest first. Each request Torii proxies streams in
// at the top as it happens; the requests ClickHouse keeps page in below,
// back to the range's start. A request shows once, whichever way it came,
// and a forwarded one shows as the node that served it. The parent keys
// this on the range and the service, so either starts it over.
export const RequestsView = ({
  view,
  names,
  serviceId,
  range
}: {
  // The live stream's grant and sources; undefined while it loads.
  view: LogView | undefined;
  // Service names by id, to say "web" for Torii's "svc-1-web".
  names: ReadonlyMap<number, string>;
  serviceId: number | null;
  range: Range;
}) => {
  const client = useQueryClient();
  const [rows, setRows] = useState<Request[]>([]);
  const [dropped, setDropped] = useState(0);
  const [live, setLive] = useState<LiveStatus>("connecting");
  const [paused, setPaused] = useState<number | null>(null);
  const [only, setOnly] = useState<Class>("all");
  const [query, setQuery] = useState("");
  const [off, setOff] = useState<ReadonlySet<string>>(new Set());
  const [stored, setStored] = useState<Stored>({
    next: null,
    loading: false,
    started: false,
    error: null,
    warnings: []
  });
  // The range's start, fixed when the view opens.
  const [from] = useState(
    () => Math.floor(Date.now() / 1000) - RANGE_MS[range] / 1000
  );
  // Lines already taken (a stream can repeat itself), the next row id, the
  // rows now (for the handlers), and what waits while paused.
  const seen = useRef(new Set<string>());
  const ids = useRef({ next: 1 });
  const current = useRef<Request[]>([]);
  const held = useRef<Incoming[]>([]);
  const pausedRef = useRef(false);
  // Where the next stored page starts, and whether one is on its way, for
  // the handlers; stored mirrors them for the view.
  const nextRef = useRef<Next | undefined>(undefined);
  const busy = useRef(false);
  const setNext = useCallback((next: Next | undefined) => {
    nextRef.current = next;
    setStored((s) => ({
      ...s,
      next: next ?? null,
      started: next !== undefined
    }));
  }, []);

  // Takes new rows into the list. When the oldest go to keep it at KEEP,
  // the next stored page starts again from the oldest row still held.
  const take = useCallback(
    (incoming: Incoming[]) => {
      const merged = mergeRequests(current.current, incoming, ids.current);
      current.current = merged.rows;
      setRows(merged.rows);
      if (merged.dropped > 0) {
        setDropped((n) => n + merged.dropped);
        if (nextRef.current !== undefined) setNext(resumeFrom(merged.rows));
      }
    },
    [setNext]
  );

  const onBatch = useCallback(
    (batch: Batch) => {
      const source = view?.sources.find((s) => s.id === batch.source);
      if (!source) return;
      if (batch.off || batch.refused) {
        setOff((s) => new Set(s).add(source.server));
      }
      const incoming: Incoming[] = [];
      for (const line of batch.lines ?? []) {
        const key = `${batch.source}\n${line.t}\n${line.m}`;
        if (seen.current.has(key)) continue;
        seen.current.add(key);
        if (seen.current.size > KEEP * 2) {
          const oldest = seen.current.values().next().value;
          if (oldest !== undefined) seen.current.delete(oldest);
        }
        const r = parseRequest(line, source.server);
        // A forward's service is the other node's; keep it to pair it.
        if (
          r &&
          (serviceId == null || r.forwarded || r.serviceId === serviceId)
        )
          incoming.push(r);
      }
      if (incoming.length === 0) return;
      if (pausedRef.current) {
        // The list keeps KEEP rows, so no more than that wait for Resume,
        // however long the pause: the oldest go.
        held.current.push(...incoming);
        if (held.current.length > KEEP)
          held.current.splice(0, held.current.length - KEEP);
      } else take(incoming);
    },
    [view, serviceId, take]
  );

  // Reads the next stored page and takes its rows. The first ends at the
  // oldest live row, or now; the rest go on from the oldest stored row.
  const loadOlder = useCallback(async () => {
    if (busy.current) return;
    let next = nextRef.current;
    if (next === undefined) {
      const oldest = current.current.at(-1);
      next = {
        to: oldest ? Math.ceil(oldest.at / 1000) : Math.floor(Date.now() / 1000)
      };
    }
    if (!next) return;
    busy.current = true;
    setStored((s) => ({ ...s, started: true, loading: true, error: null }));
    try {
      const result = await client.fetchQuery({
        ...queries.runQuery(null, {
          query: serviceId ? `http{service=${serviceId}}` : "http",
          from,
          to: Math.min(next.to, Math.floor(Date.now() / 1000)),
          before: next.before,
          limit: PAGE,
          histogram: false
        }),
        // A page is read once and never again under its key: it isn't kept.
        staleTime: 0,
        gcTime: 0
      });
      take(result.rows.map(storedRequest));
      setNext(result.before ? { before: result.before, to: next.to } : null);
      setStored((s) => ({
        ...s,
        loading: false,
        warnings: [...new Set([...s.warnings, ...result.warnings])]
      }));
    } catch (error) {
      // Trying again asks for the same page.
      setStored((s) => ({
        ...s,
        loading: false,
        started: nextRef.current !== undefined,
        error
      }));
    } finally {
      busy.current = false;
    }
  }, [client, from, serviceId, take, setNext]);

  // The first stored page loads with the view.
  const first = useRef(false);
  useEffect(() => {
    if (first.current) return;
    first.current = true;
    void loadOlder();
  }, [loadOlder]);

  const pause = () => {
    pausedRef.current = true;
    setPaused(Date.now());
  };
  const resume = () => {
    pausedRef.current = false;
    const waiting = held.current;
    held.current = [];
    setPaused(null);
    if (waiting.length) take(waiting);
  };

  const needle = query.trim().toLowerCase();
  const mine = rows.filter(
    (r) => serviceId == null || r.serviceId === serviceId
  );
  const counts = new Map<Class, number>();
  for (const r of mine) {
    const c = classOf(r.status);
    counts.set(c, (counts.get(c) ?? 0) + 1);
  }
  const shown = mine.filter(
    (r) =>
      (only === "all" || classOf(r.status) === only) &&
      (needle === "" || `${r.host}${r.path}`.toLowerCase().includes(needle))
  );

  const n = view?.sources.length ?? 0;
  const tone: LiveTone =
    paused != null || !view
      ? "quiet"
      : n === 0
        ? "stopped"
        : live === "connected"
          ? "live"
          : live === "connecting"
            ? "quiet"
            : "stopped";
  const said = !view
    ? "Connecting…"
    : n === 0
      ? "No Torii reported"
      : paused != null
        ? `Paused at ${clock(paused)}`
        : live === "connected"
          ? "Streaming"
          : live === "connecting"
            ? "Connecting…"
            : live === "rejected"
              ? "Stopped: reload the page to keep reading"
              : "Not streaming";

  const code = historyCode(stored.error);
  const problem = problemOf(stored.error);
  const shortened = shortenedMessages(stored.warnings);
  const full = rows.length >= KEEP;

  const nameOf = (r: Request) => {
    const name = r.serviceId != null ? names.get(r.serviceId) : undefined;
    return name ?? r.service;
  };

  return (
    <Section aria-labelledby="traffic-requests">
      <SectionHeader>
        <SectionTitle id="traffic-requests">Requests</SectionTitle>
        <LivePill tone={tone}>{said}</LivePill>
        <span className="ms-auto text-xs text-ink-muted">
          newest first · live, then stored back to the {range}
        </span>
      </SectionHeader>
      {view && <LiveFeed view={view} onBatch={onBatch} onStatus={setLive} />}
      <div className="flex flex-wrap items-center gap-2">
        <Segmented role="group" aria-label="Filter by status">
          {CLASSES.map((c) => (
            <button
              key={c}
              type="button"
              aria-pressed={only === c}
              onClick={() => setOnly(c)}
              className={segmentClass()}
            >
              {c === "all" ? "All" : c}{" "}
              <b>{c === "all" ? mine.length : (counts.get(c) ?? 0)}</b>
            </button>
          ))}
        </Segmented>
        <label htmlFor="requests-q" className="ms-auto text-xs text-ink-muted">
          Host or path
        </label>
        <input
          id="requests-q"
          type="search"
          autoComplete="off"
          className="w-60 font-mono"
          placeholder="example.com/api"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <Button
          type="button"
          size="small"
          disabled={!view || n === 0}
          onClick={paused != null ? resume : pause}
        >
          {paused != null ? "Resume" : "Pause"}
        </Button>
      </div>
      {off.size > 0 && (
        <p className="text-xs text-ink-faint">
          Not streaming from {[...off].join(", ")}: its agent doesn&apos;t send
          Torii&apos;s lines.
        </p>
      )}
      {code && (
        <p className="text-xs text-ink-faint">
          {code === "off"
            ? "Stored requests aren't kept: history is off. Live requests still show."
            : "Stored requests aren't available: ClickHouse isn't answering. Live requests still show."}
        </p>
      )}
      {shortened.map((m) => (
        <p key={m} className="text-xs text-ink-faint">
          {m}, so stored requests start later than the range.
        </p>
      ))}
      {dropped > 0 && (
        <p className="text-xs text-ink-faint">
          Holding the newest {formatValue(KEEP, "count")} requests: the{" "}
          {formatValue(dropped, "count")} oldest were let go to keep the page
          light.
        </p>
      )}
      <TableWrap>
        <div className="max-h-160 overflow-y-auto">
          <Table className="w-full" aria-label="Requests, newest first">
            <thead className="sticky top-0 z-10">
              <tr>
                <th>Time (UTC)</th>
                <th className="text-end">Code</th>
                <th>Method</th>
                <th>Host and path</th>
                <th className="text-end">Took</th>
                <th>Service</th>
                <th>Served by</th>
                <th>CC</th>
              </tr>
            </thead>
            <tbody className="font-mono text-xs">
              {shown.length === 0 && !stored.loading && (
                <EmptyRow columns={8}>
                  {mine.length
                    ? "No requests match."
                    : "No requests yet. Each one any app serves shows up here, with the server that answered."}
                </EmptyRow>
              )}
              {shown.map((r) => (
                <tr key={r.id}>
                  <td className="whitespace-nowrap">{clock(r.at)}</td>
                  <td className="text-end">
                    <Badge tone={statusTone(r.status)} mono>
                      {r.status}
                    </Badge>
                  </td>
                  <td>{r.method}</td>
                  <td className="w-full max-w-0">
                    <span
                      className="block truncate"
                      title={`${r.host}${r.path}`}
                    >
                      {r.host}
                      {r.path}
                    </span>
                  </td>
                  <td className="text-end whitespace-nowrap">
                    {formatValue(r.took, "ms")}
                  </td>
                  <td className="whitespace-nowrap">
                    {r.forwarded ? (
                      <span className="text-ink-faint">forwarded</span>
                    ) : r.serviceId != null ? (
                      <Link href={`/services/${r.serviceId}`}>{nameOf(r)}</Link>
                    ) : (
                      nameOf(r)
                    )}
                  </td>
                  <td className="whitespace-nowrap">
                    {r.server}
                    {r.via && (
                      <span className="text-ink-faint"> via {r.via}</span>
                    )}
                  </td>
                  <td>{r.country}</td>
                </tr>
              ))}
              {(stored.loading || (stored.next && stored.error == null)) && (
                <tr>
                  <td colSpan={8} className="text-center">
                    {stored.loading ? (
                      <span
                        className="inline-flex items-center gap-2 py-1 text-ink-faint"
                        role="status"
                      >
                        <Icon
                          name="spinner"
                          className="motion-safe:animate-spin"
                        />
                        Loading older requests
                      </span>
                    ) : full ? (
                      <span className="text-ink-faint">
                        Holding the most this view keeps. Narrow it by service,
                        or read older requests in the explorer.
                      </span>
                    ) : (
                      <Button
                        type="button"
                        size="small"
                        onClick={() => void loadOlder()}
                      >
                        Load older
                      </Button>
                    )}
                  </td>
                </tr>
              )}
              {stored.started &&
                !stored.loading &&
                !stored.next &&
                !stored.error && (
                  <tr>
                    <td colSpan={8} className="text-center text-ink-faint">
                      Start of the {range}: nothing older is kept in it.
                    </td>
                  </tr>
                )}
              {problem && (
                <tr>
                  <td colSpan={8} className="text-bad" role="alert">
                    {problem}
                  </td>
                </tr>
              )}
              {stored.error != null && !code && !problem && (
                <tr>
                  <td colSpan={8} className="text-center">
                    <span className="text-bad">
                      Meridian couldn&apos;t read stored requests.
                    </span>{" "}
                    <Button
                      type="button"
                      size="small"
                      onClick={() => void loadOlder()}
                    >
                      Try again
                    </Button>
                  </td>
                </tr>
              )}
            </tbody>
          </Table>
        </div>
      </TableWrap>
    </Section>
  );
};

// Where stored pages go on from once the oldest rows were let go: older
// than the oldest stored row still held, else before the oldest row.
const resumeFrom = (rows: Request[]): Next => {
  for (let i = rows.length - 1; i >= 0; i--) {
    const cursor = rows[i]?.cursor;
    if (cursor)
      return { before: cursor, to: Math.ceil((rows[i]?.at ?? 0) / 1000) + 1 };
  }
  const oldest = rows.at(-1);
  return oldest ? { to: Math.ceil(oldest.at / 1000) } : null;
};
