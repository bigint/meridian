"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { Chart } from "@/components/charts/chart";
import type { Range } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { isLevel, type Level, levelOf } from "@/components/logs/levels";
import { stamp } from "@/components/logs/model";
import {
  chipClass,
  ExplorerLink,
  explorerHref,
  LiveOnlyNote,
  tagClass
} from "@/components/logs/parts";
import { levelSeries } from "@/components/logs/volume";
import { Badge } from "@/components/page";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import type { Tone } from "@/components/ui/tone";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import type { Batch } from "@/lib/logs/book";
import { useLive } from "@/lib/use-live";
import { card, cardHead } from "./summary";

type LogView = components["schemas"]["LogView"];

type Span = "15m" | "1h" | "6h" | "24h" | "7d" | "30d";
const SPANS: [Span, string, number][] = [
  ["15m", "15 min", 900],
  ["1h", "1 hour", 3600],
  ["6h", "6 hours", 6 * 3600],
  ["24h", "24 hours", 86_400],
  ["7d", "7 days", 7 * 86_400],
  ["30d", "30 days", 30 * 86_400]
];
const PAGE = 100;
const MAX_STORED = 2000; // stored rows the table pages to; the explorer has the rest
const MAX_LIVE = 2000; // live lines held, shown or waiting
const MAX_SEEN = 20_000; // live identities remembered
// The catch-up between stored rows and live lines: once the first page is
// in and on each reconnect, after the wait for ClickHouse's ingest, at most
// CATCH_PAGES pages of CATCH rows. What it can't reach is said, not hidden.
const CATCH = 500;
const CATCH_PAGES = 3;
const CATCH_WAIT = 5000;
const MARGIN = 2000; // ms read back past the newest line held

// The chart kit's range for a span: the nearest one, for its time labels.
const chartRange: Record<Span, Range> = {
  "15m": "1h",
  "1h": "1h",
  "6h": "6h",
  "24h": "24h",
  "7d": "7d",
  "30d": "30d"
};

// The shortest span that reaches back to when the deployment was made.
const spanFor = (d: Deployment): Span => {
  const ago = (Date.now() - Date.parse(d.created_at)) / 1000;
  return SPANS.find(([, , s]) => s >= ago)?.[0] ?? "30d";
};

type Line = {
  id: string; // a stored row's cursor; "" when live
  key: string; // server, container, exact time, length and hash: shared with its twin
  own: string; // a live line's identity on its own source; "" when stored
  live: boolean;
  ts: string;
  ms: number;
  level: Level;
  message: string;
  server: string;
};

const levelTone: Record<Level, Tone> = {
  debug: "mute",
  info: "mute",
  warn: "warn",
  error: "bad"
};
const messageTone: Record<Level, string> = {
  debug: "text-ink-muted",
  info: "text-ink",
  warn: "text-warn",
  error: "text-bad"
};

const two = (n: number) => String(n).padStart(2, "0");
const months = "Jan Feb Mar Apr May Jun Jul Aug Sep Oct Nov Dec".split(" ");
const when = (ms: number, long: boolean): string => {
  const d = new Date(ms);
  const time = `${two(d.getUTCHours())}:${two(d.getUTCMinutes())}:${two(d.getUTCSeconds())}.${String(d.getUTCMilliseconds()).padStart(3, "0")}`;
  return long ? `${months[d.getUTCMonth()]} ${d.getUTCDate()} ${time}` : time;
};

const number = (n: number) => n.toLocaleString("en-US");

// A deployment's runtime logs, newest first: its stored lines over a span
// (logs{deployment=<id>}), and while it runs, its containers' lines live on
// top. Without ClickHouse, the live lines only.
export const RuntimeLogs = ({
  d,
  service,
  live,
  days
}: {
  d: Deployment;
  service: { id: number; name: string; project: { id: number } };
  // The service's live view, when this deployment is the one running.
  live: LogView | null;
  days: number | undefined;
}) => {
  const query = `logs{deployment=${d.id}}`;
  const [span, setSpan] = useState<Span>(() => spanFor(d));
  // The window opens with the page and stays until Refresh or another span,
  // so neither a refocus nor the page's refresh shifts the pages read.
  const [window, setWindow] = useState(() => ({
    ...windowOf(spanFor(d)),
    generation: 0
  }));
  const [hide, setHide] = useState<ReadonlySet<Level>>(new Set());
  const [following, setFollowing] = useState(true);
  const [older, setOlder] = useState<{
    lines: Line[];
    before?: string;
    state: "idle" | "loading" | "failed";
  }>({ lines: [], state: "idle" });
  // Live lines, shown (fresh) or waiting for Load newer, and how many each
  // let go past MAX_LIVE: one state, so each change is one pure update.
  const [held, setHeld] = useState<Held>({
    fresh: [],
    waiting: [],
    dropped: { fresh: 0, waiting: 0 }
  });
  const { fresh, waiting, dropped } = held;
  const seen = useRef(new Set<string>());
  // Stored rows the catch-up read between the pages and the live lines,
  // for this window's generation, and the span it couldn't reach.
  const [newer, setNewer] = useState<{
    generation: number;
    lines: Line[];
    gap: { from: number; to: number } | null;
  }>({ generation: 0, lines: [], gap: null });

  const first = useQuery(
    pinned(
      queries.runQuery(service.project.id, {
        query,
        from: window.from,
        to: window.to,
        limit: PAGE
      }),
      window.generation
    )
  );
  const code = historyCode(first.error);
  const off = code === "off";

  const paged = (first.data?.rows ?? []).map(lineOf).filter(isLine);

  const reset = (next: Span, generation: number) => {
    setSpan(next);
    setWindow({ ...windowOf(next), generation });
    setOlder({ lines: [], state: "idle" });
  };
  const pick = (next: Span) => reset(next, window.generation);
  // Live lines stay: the new page may not reach the newest of them yet.
  const refresh = () => reset(span, window.generation + 1);

  const caught = newer.generation === window.generation ? newer : null;
  const heldIds = new Set([...paged, ...older.lines].map((l) => l.id));
  const stored = [
    ...(caught?.lines.filter((l) => !heldIds.has(l.id)) ?? []),
    ...paged
  ];

  const client = useQueryClient();
  const count = stored.length + older.lines.length;
  const before = older.lines.length ? older.before : first.data?.before;
  const full = count >= MAX_STORED;
  const loadOlder = async () => {
    if (!before || full || older.state === "loading") return;
    const held = stored.map((l) => l.id);
    setOlder((o) => ({ ...o, state: "loading" }));
    try {
      const page = await client.fetchQuery(
        pinned(
          queries.runQuery(service.project.id, {
            query,
            from: window.from,
            to: window.to,
            before,
            limit: PAGE
          }),
          window.generation
        )
      );
      // Rows held already (the catch-up can read back past the first
      // page) aren't added twice.
      setOlder((o) => {
        const ids = new Set([...held, ...o.lines.map((l) => l.id)]);
        return {
          lines: [
            ...o.lines,
            ...page.rows
              .map(lineOf)
              .filter(isLine)
              .filter((l) => !ids.has(l.id))
          ],
          before: page.before,
          state: "idle"
        };
      });
    } catch {
      setOlder((o) => ({ ...o, state: "failed" }));
    }
  };

  // Live lines. Paused, they wait for Load newer. Each list keeps the
  // newest MAX_LIVE and counts what it let go.
  const sources = new Map(live?.sources.map((s) => [s.id, s]) ?? []);
  const received = (data: unknown) => {
    const batch = data as Batch;
    const source = sources.get(batch.source);
    if (source == null || !batch.lines?.length) return;
    const server = source.server;
    const replica = source.container_id.slice(0, 12);
    const lines: Line[] = [];
    for (const raw of batch.lines) {
      const at = stamp(raw.t);
      const b = identity(at?.exact ?? raw.t, raw.m);
      const own = `${batch.source}|${b}`;
      if (seen.current.has(own)) continue;
      seen.current.add(own);
      if (seen.current.size > MAX_SEEN) {
        const oldest = seen.current.values().next().value;
        if (oldest !== undefined) seen.current.delete(oldest);
      }
      const stream = raw.s === "err" ? "err" : "out";
      lines.push({
        id: "",
        key: `${server}|${replica}|${b}`,
        own,
        live: true,
        ts: raw.t,
        ms: at?.key ?? Date.now(),
        level: levelOf(raw.m, stream),
        message: raw.m,
        server
      });
    }
    if (!lines.length) return;
    lines.reverse();
    const which = following ? "fresh" : "waiting";
    setHeld((h) => {
      const next = [...lines, ...h[which]];
      const over = Math.max(0, next.length - MAX_LIVE);
      return {
        ...h,
        [which]: next.slice(0, MAX_LIVE),
        dropped: { ...h.dropped, [which]: h.dropped[which] + over }
      };
    });
  };
  const resume = () =>
    setHeld((h) => {
      const next = [...h.waiting, ...h.fresh];
      return {
        fresh: next.slice(0, MAX_LIVE),
        waiting: [],
        dropped: {
          fresh:
            h.dropped.fresh +
            h.dropped.waiting +
            Math.max(0, next.length - MAX_LIVE),
          waiting: 0
        }
      };
    });

  // The catch-up. A gap opens between the newest stored row and the live
  // lines when more lines than the agent's backlog land before the page
  // opens or while the stream is down. Once the first page is in, and on
  // each reconnect, it reads the rows from the newest line held until the
  // oldest live line after it: newest first, bounded, the histogram skipped.
  // A Refresh, another span or leaving the page drops what's in flight.
  const alive = useRef(true);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      if (timer.current) clearTimeout(timer.current);
    };
  }, []);
  const latest = useRef({
    generation: window.generation,
    lines: [] as Line[],
    floor: Number.NEGATIVE_INFINITY
  });
  useEffect(() => {
    latest.current = {
      generation: window.generation,
      lines: [...fresh, ...waiting, ...stored],
      // The first page holds every row from its oldest on: a catch-up
      // never reads before it.
      floor: paged.at(-1)?.ms ?? Number.NEGATIVE_INFINITY
    };
  });
  const catchUp = async (mark: number, generation: number) => {
    const now = latest.current;
    if (!alive.current || now.generation !== generation) return;
    let after = Number.POSITIVE_INFINITY;
    for (const l of now.lines)
      if (l.live && l.ms > mark) after = Math.min(after, l.ms);
    const from = Math.floor(Math.max(mark - MARGIN, now.floor) / 1000);
    const to = Number.isFinite(after)
      ? Math.floor(after / 1000) + 1
      : Math.ceil(Date.now() / 1000) + 60;
    if (to <= from) return;
    const read: Line[] = [];
    let cursor: string | undefined;
    let done = false;
    try {
      for (let i = 0; i < CATCH_PAGES; i++) {
        const page = await client.fetchQuery({
          ...queries.runQuery(service.project.id, {
            query,
            from,
            to,
            before: cursor,
            limit: CATCH,
            histogram: false
          }),
          staleTime: 0,
          gcTime: 0
        });
        if (!alive.current || latest.current.generation !== generation) return;
        read.push(...page.rows.map(lineOf).filter(isLine));
        cursor = page.before;
        if (!cursor) {
          done = true;
          break;
        }
      }
    } catch {
      if (!alive.current || latest.current.generation !== generation) return;
    }
    const oldestRead = read.at(-1)?.ms ?? null;
    setNewer((n) => {
      const was = n.generation === generation ? n : null;
      const ids = new Set(was?.lines.map((l) => l.id));
      const lines = [
        ...(was?.lines ?? []),
        ...read.filter((l) => !ids.has(l.id))
      ]
        .sort((a, b) => b.ms - a.ms)
        .slice(0, MAX_STORED);
      const gap = done
        ? (was?.gap ?? null)
        : {
            from: mark,
            to: oldestRead ?? (Number.isFinite(after) ? after : Date.now())
          };
      return { generation, lines, gap };
    });
  };
  const schedule = (mark: number) => {
    if (!live) return;
    if (timer.current) clearTimeout(timer.current);
    const generation = window.generation;
    timer.current = setTimeout(() => {
      timer.current = null;
      void catchUp(mark, generation);
    }, CATCH_WAIT);
  };
  const scheduleRef = useRef(schedule);
  useEffect(() => {
    scheduleRef.current = schedule;
  });
  const firstData = first.data;
  useEffect(() => {
    if (!firstData) return;
    const newest = firstData.rows.map(lineOf).find(isLine);
    scheduleRef.current(newest?.ms ?? firstData.from * 1000);
  }, [firstData]);
  // Reconnected: bridge from the newest line held when it dropped.
  const connected = () => {
    if (!first.data) return;
    let mark = Number.NEGATIVE_INFINITY;
    for (const l of latest.current.lines) mark = Math.max(mark, l.ms);
    if (Number.isFinite(mark)) schedule(mark);
  };

  // A live line a stored row stands for is not shown twice: one live line
  // to one stored row, so two replicas' identical lines both stay. The rest
  // go in by time, newest first.
  // While older stored rows are still to load, a live line older than the
  // oldest one held waits for them, so the two don't interleave.
  const twins = new Map<string, number>();
  let floor = Number.NEGATIVE_INFINITY;
  for (const l of [...stored, ...older.lines]) {
    twins.set(l.key, (twins.get(l.key) ?? 0) + 1);
    if (before)
      floor = floor === Number.NEGATIVE_INFINITY ? l.ms : Math.min(floor, l.ms);
  }
  const current = fresh.filter((l) => {
    const n = twins.get(l.key) ?? 0;
    if (n > 0) twins.set(l.key, n - 1);
    return n === 0 && l.ms >= floor;
  });
  const shown = [...current, ...stored, ...older.lines]
    .filter((l) => !hide.has(l.level))
    .sort((a, b) => b.ms - a.ms);
  const long = (SPANS.find(([s]) => s === span)?.[2] ?? 0) >= 86_400;
  // Two identical lines (two replicas, or a line logged twice) share an
  // identity: the second and on count up.
  const counted = new Map<string, number>();
  const keyOf = (l: Line) => {
    const k = l.own || l.key;
    const n = counted.get(k) ?? 0;
    counted.set(k, n + 1);
    return `${k}:${n}`;
  };
  const total = first.data
    ? first.data.histogram.buckets.reduce(
        (n, b) => n + Object.values(b.counts).reduce((a, c) => a + c, 0),
        0
      )
    : null;

  const scrolled = (el: HTMLDivElement) => {
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 48) void loadOlder();
  };

  return (
    <div className="flex flex-col gap-2">
      {live && (
        <LiveFeed view={live} onBatch={received} onConnect={connected} />
      )}
      <section className={card} aria-labelledby="h-runtime">
        <div className={cardHead}>
          <span id="h-runtime" className="inline-flex items-center gap-2">
            Runtime logs
            <span className="text-xs font-normal text-ink-muted">
              ·{" "}
              {off || total == null
                ? "live"
                : `${number(total)} row${total === 1 ? "" : "s"}`}
            </span>
          </span>
          {first.data && (
            <span className="inline-flex items-center gap-1.5">
              <Button
                type="button"
                variant="plain"
                size="small"
                onClick={refresh}
                data-tooltip="Read the newest stored rows again"
              >
                Refresh
              </Button>
              <ExplorerLink
                href={explorerHref(service.project.id, query, span)}
              />
            </span>
          )}
        </div>
        <div className="flex flex-col gap-3 p-4">
          <div className="flex flex-wrap items-center gap-2">
            {off ? (
              <LiveOnlyNote />
            ) : (
              <>
                <span
                  className={cx(tagClass, "font-mono text-xs text-ink")}
                  data-tooltip="Fixed to this deployment"
                >
                  <Icon name="logs" className="text-ink-muted" />
                  {query}
                </span>
                <Segmented role="group" aria-label="Time range">
                  {SPANS.map(([value, label]) => (
                    <button
                      key={value}
                      type="button"
                      className={segmentClass()}
                      aria-pressed={span === value}
                      onClick={() => pick(value)}
                    >
                      {label}
                    </button>
                  ))}
                </Segmented>
              </>
            )}
            {live && (
              <button
                type="button"
                className={cx(chipClass, "ms-auto")}
                aria-pressed={following}
                data-tooltip={`Live lines from every running container of ${service.name}`}
                onClick={() => {
                  if (!following) resume();
                  setFollowing(!following);
                }}
              >
                {following ? (
                  <span
                    className="size-2 rounded-full bg-ok"
                    aria-hidden="true"
                  />
                ) : (
                  <Icon name="unknown" />
                )}
                {following ? "Live" : "Paused"}
              </button>
            )}
          </div>
          {!off && (
            <HistoryState query={first}>
              {(result) => {
                const { series, totals } = levelSeries(result);
                return (
                  <div className="flex flex-col gap-2">
                    <Chart
                      title="Log lines by level"
                      kind="bars"
                      unit="count"
                      series={series.filter((s) => !hide.has(s.key as Level))}
                      range={chartRange[span]}
                      from={result.from}
                      to={result.to}
                      height={56}
                      bare
                    />
                    {/* biome-ignore lint/a11y/useSemanticElements: a group of toggle buttons outside any form, so not a fieldset */}
                    <div
                      className="flex flex-wrap gap-1.5"
                      role="group"
                      aria-label="Levels"
                    >
                      {series.map((s) => (
                        <button
                          key={s.key}
                          type="button"
                          className={cx(chipClass, "h-6 text-xs")}
                          aria-pressed={!hide.has(s.key as Level)}
                          onClick={() =>
                            setHide((was) => {
                              const next = new Set(was);
                              if (!next.delete(s.key as Level))
                                next.add(s.key as Level);
                              return next;
                            })
                          }
                        >
                          <span
                            className={cx(
                              "h-1 w-2.5 rounded-full",
                              keyTone[s.key] ?? "bg-chart-1"
                            )}
                            aria-hidden="true"
                          />
                          {s.key}{" "}
                          <b className="font-semibold text-ink">
                            {number(totals[s.key] ?? 0)}
                          </b>
                        </button>
                      ))}
                    </div>
                  </div>
                );
              }}
            </HistoryState>
          )}
        </div>
        {!following && waiting.length > 0 && (
          <div className="flex justify-center border-t border-line p-2">
            <Button type="button" variant="plain" size="small" onClick={resume}>
              <Icon name="upload" />
              Load newer ({number(waiting.length)})
              {dropped.waiting > 0 &&
                ` · ${number(dropped.waiting)} more came and went`}
            </Button>
          </div>
        )}
        <div
          className="max-h-[32rem] overflow-auto border-t border-line"
          onScroll={(e) => scrolled(e.currentTarget)}
        >
          <table className="w-full border-collapse text-sm">
            <thead className="sticky top-0 bg-surface">
              <tr className="text-left text-2xs font-medium tracking-wide text-ink-muted uppercase">
                <th className="w-36 py-2 ps-4 pe-3 font-medium">Timestamp</th>
                <th className="w-24 px-3 py-2 font-medium">Service</th>
                <th className="py-2 ps-3 pe-4 font-medium">Message</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((l) => (
                <tr
                  key={keyOf(l)}
                  className="border-t border-line align-baseline hover:bg-raised/50"
                >
                  <td
                    className="py-2 ps-4 pe-3 font-mono text-xs whitespace-nowrap text-ink-muted"
                    data-tooltip={l.ts}
                  >
                    {when(l.ms, long)}
                  </td>
                  <td className="px-3 py-2">
                    <Link href={`/services/${service.id}`}>{service.name}</Link>
                  </td>
                  <td className="py-2 ps-3 pe-4 font-mono text-xs">
                    <span
                      className={cx(
                        "inline-flex items-baseline gap-2 wrap-anywhere",
                        messageTone[l.level]
                      )}
                    >
                      <Badge tone={levelTone[l.level]}>{l.level}</Badge>
                      <span className="min-w-0">{l.message}</span>
                    </span>
                  </td>
                </tr>
              ))}
              {shown.length === 0 && (
                <tr>
                  <td
                    colSpan={3}
                    className="px-4 py-8 text-center text-ink-muted"
                  >
                    {first.isPending && !off
                      ? "Reading the stored lines…"
                      : live
                        ? "No lines in this range yet. New lines show here as they come."
                        : off
                          ? "No live lines: this deployment isn't running."
                          : "No lines in this range."}
                  </td>
                </tr>
              )}
            </tbody>
          </table>
          {full && before && (
            <p className="p-3 text-center text-xs text-ink-muted">
              The table stops at {number(MAX_STORED)} stored rows. Open in
              explorer for the rest.
            </p>
          )}
          {caught?.gap && (
            <p className="p-3 text-center text-xs text-ink-muted">
              Not every row logged between {when(caught.gap.from, long)} and{" "}
              {when(caught.gap.to, long)} is shown. Open in explorer to read
              them.
            </p>
          )}
          {dropped.fresh > 0 && (
            <p className="p-3 text-center text-xs text-ink-muted">
              {number(dropped.fresh)} older live line
              {dropped.fresh === 1 ? " was" : "s were"} let go: the table keeps
              the newest {number(MAX_LIVE)}.
            </p>
          )}
          {older.state === "loading" && (
            <p className="p-3 text-center text-xs text-ink-muted">
              Loading older rows…
            </p>
          )}
          {older.state === "failed" && (
            <p className="p-3 text-center text-xs text-ink-muted">
              Meridian couldn&apos;t load older rows.{" "}
              <button
                type="button"
                className="text-accent hover:underline"
                onClick={() => void loadOlder()}
              >
                Try again
              </button>
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
          <span>
            {off
              ? "Lines as they arrive. Nothing is kept after you leave the page."
              : `Showing the newest ${number(shown.length)}${total != null ? ` of ${number(total)}` : ""} rows.${before && !full ? " Scrolling to the end loads older rows." : ""}`}
          </span>
          <span className="ms-auto">
            {live
              ? `Live from every running container of ${service.name}: ${live.sources.map((s) => s.title).join(", ")}`
              : `Deployment #${d.id}`}{" "}
            ·{" "}
            {off
              ? "live from the agent"
              : `stored in ClickHouse${days ? ` for ${days} days` : ""}`}
          </span>
        </div>
      </section>
      <p className="text-xs text-ink-muted">
        Runtime logs always show. Live lines come straight from the agent; with
        ClickHouse connected, stored lines go back{" "}
        {days ? `${days} days` : "as far as it keeps them"}. The build log above
        stays either way: Meridian keeps its last 1 MiB in its own database.
      </p>
    </div>
  );
};

const keyTone: Record<string, string> = {
  info: "bg-chart-1",
  debug: "bg-mute",
  warn: "bg-warn",
  error: "bg-bad"
};

const windowOf = (span: Span): { from: number; to: number } => {
  const seconds = SPANS.find(([s]) => s === span)?.[2] ?? 3600;
  const to = Math.ceil(Date.now() / 1000) + 1;
  return { from: to - seconds, to };
};

const lineOf = (raw: Record<string, unknown>): Line | null => {
  const id = typeof raw.id === "string" ? raw.id : "";
  const ts = typeof raw.ts === "string" ? raw.ts : "";
  const at = stamp(ts);
  if (!at) return null;
  const server = typeof raw.server === "string" ? raw.server : "";
  const replica = typeof raw.replica === "string" ? raw.replica : "";
  const message = typeof raw.message === "string" ? raw.message : "";
  const stream = raw.stream === "stderr" ? "err" : "out";
  return {
    id,
    key: `${server}|${replica}|${identity(at.exact, message)}`,
    own: "",
    live: false,
    ts,
    ms: at.key,
    level: isLevel(raw.level) ? raw.level : levelOf(message, stream),
    message,
    server
  };
};

const isLine = (l: Line | null): l is Line => l != null;

// FNV-1a over the text: what the repeat check keeps instead of the line.
const identity = (exact: string, message: string): string => {
  let h = 0x811c9dc5;
  for (let i = 0; i < message.length; i++) {
    h ^= message.charCodeAt(i);
    h = Math.imul(h, 0x01000193);
  }
  return `${exact}|${message.length}|${(h >>> 0).toString(36)}`;
};

// A stored page is read once for the window shown: no refetch on focus or
// on the page's refresh. Refresh reads it again under a new generation.
const pinned = <T extends { queryKey: readonly unknown[] }>(
  options: T,
  generation: number
) => {
  return {
    ...options,
    queryKey: ["deployment-logs", generation, ...options.queryKey.slice(2)],
    staleTime: Number.POSITIVE_INFINITY,
    refetchOnWindowFocus: false
  };
};

// Hands the live view's batches on; renders nothing.
const LiveFeed = ({
  view,
  onBatch,
  onConnect
}: {
  view: LogView;
  onBatch: (data: unknown) => void;
  onConnect: () => void;
}) => {
  useLive({ stream: view.stream, grant: view.grant }, onBatch, (status) => {
    if (status === "connected") onConnect();
  });
  return null;
};

type Held = {
  fresh: Line[];
  waiting: Line[];
  dropped: { fresh: number; waiting: number };
};
