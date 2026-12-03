"use client";

import Link from "next/link";
import { useRef, useState } from "react";
import { formatValue } from "@/components/charts/format";
import { Badge } from "@/components/page";
import { Button } from "@/components/ui/button";
import { LivePill, type LiveTone } from "@/components/ui/live-pill";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { EmptyRow, Table, TableWrap } from "@/components/ui/table";
import type { components } from "@/lib/api/schema";
import { useLive } from "@/lib/use-live";
import {
  CLASSES,
  type Class,
  classOf,
  clock,
  KEEP,
  mergeRequests,
  parseRequest,
  type Request,
  serviceId
} from "./requests";
import { statusTone } from "./stored-requests";

type LogView = components["schemas"]["LogView"];

type Batch = {
  source: number;
  lines?: { t: string; s: string; m: string }[];
  off?: boolean;
  refused?: string;
};

// The live tail: each request Torii proxies across the fleet as it happens,
// newest first. Nothing is stored; leave the page and the rows are gone.
export function LiveTail({
  view,
  names
}: {
  view: LogView;
  // Service names by id, to say "web" for "svc-1-web".
  names: ReadonlyMap<number, string>;
}) {
  const [rows, setRows] = useState<Request[]>([]);
  const [paused, setPaused] = useState<number | null>(null);
  const [only, setOnly] = useState<Class>("all");
  const [query, setQuery] = useState("");
  const [off, setOff] = useState<ReadonlySet<string>>(new Set());
  // Lines already taken (a backlog can come twice), and the next row id.
  const seen = useRef(new Set<string>());
  const ids = useRef({ next: 1 });
  // While paused, new rows wait here.
  const held = useRef<Request[]>([]);
  const pausedRef = useRef(false);

  const take = (list: Request[], incoming: Omit<Request, "id">[]) =>
    mergeRequests(list, incoming, ids.current);

  const status = useLive({ stream: view.stream, grant: view.grant }, (data) => {
    const batch = data as Batch;
    const source = view.sources.find((s) => s.id === batch.source);
    if (!source) return;
    if (batch.off || batch.refused) {
      setOff((s) => new Set(s).add(source.server));
    }
    const incoming: Omit<Request, "id">[] = [];
    for (const line of batch.lines ?? []) {
      const key = `${batch.source}\n${line.t}\n${line.m}`;
      if (seen.current.has(key)) continue;
      seen.current.add(key);
      if (seen.current.size > KEEP * 4) {
        const oldest = seen.current.values().next().value;
        if (oldest !== undefined) seen.current.delete(oldest);
      }
      const r = parseRequest(line, source.server);
      if (r) incoming.push(r);
    }
    if (incoming.length === 0) return;
    if (pausedRef.current) {
      held.current.push(...(incoming as Request[]));
      return;
    }
    setRows((list) => take(list, incoming));
  });

  const pause = () => {
    pausedRef.current = true;
    setPaused(Date.now());
  };
  const resume = () => {
    pausedRef.current = false;
    const waiting = held.current;
    held.current = [];
    setPaused(null);
    if (waiting.length) setRows((list) => take(list, waiting));
  };

  const needle = query.trim().toLowerCase();
  const counts = new Map<Class, number>();
  for (const r of rows)
    counts.set(classOf(r.status), (counts.get(classOf(r.status)) ?? 0) + 1);
  const shown = rows.filter(
    (r) =>
      (only === "all" || classOf(r.status) === only) &&
      (needle === "" || `${r.host}${r.path}`.toLowerCase().includes(needle))
  );

  const tone: LiveTone =
    paused != null
      ? "quiet"
      : status === "connected"
        ? "live"
        : status === "connecting"
          ? "quiet"
          : "stopped";
  const said =
    paused != null
      ? `Paused at ${clock(paused)}`
      : status === "connected"
        ? "Streaming"
        : status === "connecting"
          ? "Connecting…"
          : status === "rejected"
            ? "Stopped: reload the page to keep reading"
            : "Not streaming";

  const nameOf = (service: string) => {
    const id = serviceId(service);
    const name = id != null ? names.get(id) : undefined;
    return { id, name: name ?? service };
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <LivePill tone={tone}>{said}</LivePill>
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
              <b>{c === "all" ? rows.length : (counts.get(c) ?? 0)}</b>
            </button>
          ))}
        </Segmented>
        <label htmlFor="tail-q" className="ms-auto text-xs text-ink-muted">
          Host or path
        </label>
        <input
          id="tail-q"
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
      <TableWrap>
        <div className="max-h-120 overflow-y-auto">
          <Table className="w-full" aria-label="Requests, newest first">
            <thead>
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
              {shown.length === 0 && (
                <EmptyRow columns={8}>
                  {rows.length
                    ? "No requests match."
                    : "No requests yet. Each one any app serves shows up here, with the server that answered."}
                </EmptyRow>
              )}
              {shown.map((r) => {
                const svc = nameOf(r.service);
                return (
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
                      ) : svc.id != null ? (
                        <Link href={`/services/${svc.id}`}>{svc.name}</Link>
                      ) : (
                        svc.name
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
                );
              })}
            </tbody>
          </Table>
        </div>
      </TableWrap>
    </div>
  );
}
