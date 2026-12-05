"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  HistoryUnavailable,
  historyCode
} from "@/components/charts/history-state";
import { card } from "@/components/deployment/summary";
import { explorerHref, type Filters } from "@/components/explorer/filters";
import { Icon } from "@/components/icon";
import { stamp } from "@/components/logs/model";
import { OlderBar, type OlderState } from "@/components/logs/older-bar";
import { ExplorerLink } from "@/components/logs/parts";
import { Spinner } from "@/components/pending";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { CardHeader } from "@/components/ui/card";
import { LivePill } from "@/components/ui/live-pill";
import { Rows, useVirtualRows } from "@/components/ui/virtual";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { formatNumber, pluralize } from "@/lib/text";
import { clockSeconds } from "@/lib/time";
import { useCopy } from "@/lib/use-copy";
import { useLive } from "@/lib/use-live";

const PAGE = 1000; // stored lines a page
const MAX_STORED = 50_000; // stored lines the page holds; the explorer has the rest
const MAX_LIVE = 1 << 20; // characters a build's live log keeps, as Meridian keeps 1 MB
const NEAR_END = 24; // px from the end that still counts as the end
const ROW = 20; // px a line takes before it is measured
const lineCount = (text: string) =>
  text ? text.split("\n").filter(Boolean).length : 0;

// Which log the card shows: the live one while it builds, the stored copy
// of one Meridian cut, or Meridian's own.
type Mode = "live" | "stored" | "kept";

// A build's log: what Meridian kept, live while it builds. When Meridian's
// copy was cut, the stored rows stand in for it.
export const BuildLog = ({
  d,
  log,
  truncated,
  building,
  projectId
}: {
  d: Deployment;
  log: string;
  // Meridian kept only the log's last 1 MB.
  truncated: boolean;
  building: boolean;
  projectId: string;
}) => {
  const cut = !building && truncated;
  const mode: Mode = building ? "live" : cut ? "stored" : "kept";
  // The text the live or stored view shows, as it last said; Meridian's
  // own log until it has. Copy and the count read the same text as the
  // view, so they never lag behind it.
  const [reported, setReported] = useState<{ mode: Mode; text: string }>({
    mode,
    text: log
  });
  const shown = reported.mode === mode ? reported.text : log;
  const report = useCallback(
    (text: string) => setReported({ mode, text }),
    [mode]
  );
  const { copied, copy } = useCopy();
  return (
    <section className={card} aria-labelledby="h-build-log">
      <CardHeader id="h-build-log" title="Build log">
        <span className="inline-flex items-center gap-2">
          <span className="text-xs font-normal text-ink-muted">
            {cut
              ? "cut to its last 1 MB here"
              : pluralize(lineCount(shown), "line")}
          </span>
          <Button
            type="button"
            variant="plain"
            size="small"
            onClick={() => void copy(shown)}
            disabled={!shown}
          >
            <Icon name={copied ? "copied" : "copy"} />
            {copied ? "Copied" : "Copy log"}
          </Button>
          <span role="status" className="sr-only">
            {copied ? "Copied" : ""}
          </span>
        </span>
      </CardHeader>
      <div className="p-4">
        {mode === "live" ? (
          <LiveLog deploymentId={d.id} log={log} onText={report} />
        ) : mode === "stored" ? (
          <Stored d={d} log={log} projectId={projectId} onText={report} />
        ) : (
          <Log text={log} />
        )}
      </div>
    </section>
  );
};

// The end of text past MAX_LIVE characters let go, at a line's start.
const keepEnd = (text: string): { text: string; trimmed: boolean } => {
  if (text.length <= MAX_LIVE) return { text, trimmed: false };
  const keep = text.slice(-MAX_LIVE);
  const line = keep.indexOf("\n");
  return { text: line >= 0 ? keep.slice(line + 1) : keep, trimmed: true };
};

// How much of a chunk's start text already ends with: what was received
// while the stored log was read again, and is in it already.
const overlap = (text: string, chunks: readonly string[]): number => {
  for (let n = chunks.length; n > 0; n--)
    if (text.endsWith(chunks.slice(0, n).join(""))) return n;
  return 0;
};

const LiveLog = ({
  deploymentId,
  log,
  onText
}: {
  deploymentId: string;
  log: string;
  onText: (text: string) => void;
}) => {
  // The text as it was when the stream opened; a refresh of the page
  // mustn't add it twice.
  const [start] = useState(log);
  // The whole text so far, its start let go past MAX_LIVE characters (at
  // a line's start), and whether that happened.
  const [built, setBuilt] = useState({ text: start, trimmed: false });
  // A build stream sends no backlog: what was logged while it was down (or
  // before it opened) is read from Meridian's copy on each connect. Chunks
  // that come meanwhile wait here, so the read doesn't drop or repeat them.
  const client = useQueryClient();
  const reading = useRef<string[] | null>(null);
  // A reconnect while a read is out: that read may predate the drop, so
  // another follows it.
  const again = useRef(false);
  const readKept = () => {
    const chunks: string[] = [];
    reading.current = chunks;
    again.current = false;
    client
      .fetchQuery({ ...queries.buildLog(deploymentId), staleTime: 0 })
      .then(
        (read) => {
          const rest = chunks.slice(overlap(read.log, chunks)).join("");
          setBuilt((was) => {
            const next = keepEnd(read.log + rest);
            return {
              text: next.text,
              trimmed: was.trimmed || read.truncated || next.trimmed
            };
          });
        },
        () => {
          // Meridian's copy couldn't be read: the stream carries on.
          setBuilt((was) => {
            const next = keepEnd(was.text + chunks.join(""));
            return { text: next.text, trimmed: was.trimmed || next.trimmed };
          });
        }
      )
      .finally(() => {
        if (reading.current !== chunks) return;
        reading.current = null;
        if (again.current) readKept();
      });
  };
  const status = useLive(
    { stream: "build", deployment_id: deploymentId },
    (data, type) => {
      if (type !== "build" || typeof data !== "string") return;
      if (reading.current) {
        reading.current.push(data);
        return;
      }
      setBuilt((was) => {
        const next = keepEnd(was.text + data);
        return { text: next.text, trimmed: was.trimmed || next.trimmed };
      });
    },
    (changed) => {
      if (changed !== "connected") return;
      if (reading.current) again.current = true;
      else readKept();
    }
  );
  const { text, trimmed } = built;
  useEffect(() => onText(text), [text, onText]);
  return (
    <div className="flex flex-col gap-2">
      <div>
        {status === "connected" ? (
          <LivePill tone="live">Live</LivePill>
        ) : status === "rejected" ? (
          <LivePill tone="stopped">Stopped: reload to try again</LivePill>
        ) : (
          <LivePill tone="quiet">Connecting…</LivePill>
        )}
      </div>
      {trimmed && (
        <p className="text-xs text-ink-muted">
          The start of this log was let go: the page keeps its last 1 MB while
          it builds, as Meridian does.
        </p>
      )}
      <Log text={text} follow />
    </div>
  );
};

// The log box: a log region screen readers don't read out line by line
// (it would never stop while a build runs), that takes focus so the keyboard
// can scroll it.
const box =
  "max-h-[36rem] overflow-auto rounded-card border border-line bg-surface py-2 font-mono text-xs/5 [overflow-anchor:none]";

// A line's colour: a WARN or an ERROR in it.
const lineTone = (line: string): string | undefined => {
  if (/\b(ERROR|error:|FAILED|failed:)/.test(line)) return "text-bad";
  if (/\b(WARN|WARNING|warn:)/.test(line)) return "text-warn";
  return undefined;
};

// The whole log as text, a line at a time, only the lines in view drawn.
// Following, it opens at its end and stays there as text comes, unless the
// reader scrolled up to read.
const Log = ({ text, follow = false }: { text: string; follow?: boolean }) => {
  const scroller = useRef<HTMLDivElement>(null);
  const lines = useMemo(() => {
    const all = text.split("\n");
    if (all.at(-1) === "") all.pop();
    return all;
  }, [text]);
  const [atEnd, setAtEnd] = useState(true);
  const list = useVirtualRows({
    rows: lines,
    keyOf: (_, i) => i,
    scroller,
    estimate: ROW,
    newest: "end",
    follow: follow && atEnd
  });
  if (!text)
    return <p className="text-sm text-ink-muted">Nothing logged yet.</p>;
  return (
    <div
      ref={scroller}
      role="log"
      aria-label="Build log"
      aria-live="off"
      // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling log must take focus so the keyboard can scroll it
      tabIndex={0}
      className={box}
      onScroll={(e) => {
        const el = e.currentTarget;
        setAtEnd(el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_END);
      }}
    >
      <Rows list={list}>
        {list.items.map((item) => (
          <div
            key={item.key}
            ref={list.measure}
            data-index={item.index}
            className="min-h-5 px-3.5 wrap-anywhere whitespace-pre-wrap"
          >
            {lines[item.index]}
          </div>
        ))}
      </Rows>
    </div>
  );
};

type Row = { key: string; ms: number; ts: string; message: string };

const toRows = (rows: Record<string, unknown>[]): Row[] =>
  rows
    .map((r) => {
      const ts = typeof r.ts === "string" ? r.ts : "";
      const at = stamp(ts);
      return at
        ? {
            key: typeof r.id === "string" ? r.id : `${ts}${String(r.message)}`,
            ms: at.key,
            ts,
            message: typeof r.message === "string" ? r.message : ""
          }
        : null;
    })
    .filter((r): r is Row => r != null)
    .reverse();

// The stored rows of a log Meridian cut, oldest first, a page at a time
// from the end; Meridian's own tail while they can't be read.
const Stored = ({
  d,
  log,
  projectId,
  onText
}: {
  d: Deployment;
  log: string;
  projectId: string;
  onText: (text: string) => void;
}) => {
  const filters: Filters = { source: "build_logs", deployment: d.id };
  const [range] = useState(() => {
    const from = Math.floor(Date.parse(d.created_at) / 1000) - 60;
    const end = d.finished_at ? Date.parse(d.finished_at) : Date.now();
    return { from, to: Math.ceil(end / 1000) + 60 };
  });
  const first = useQuery({
    ...queries.runQuery(projectId, {
      ...filters,
      from: range.from,
      to: range.to,
      limit: PAGE
    }),
    staleTime: Infinity
  });
  const [earlier, setEarlier] = useState<{
    rows: Row[];
    before?: string;
    state: OlderState;
  }>({ rows: [], state: "idle" });
  const client = useQueryClient();
  const before = earlier.rows.length ? earlier.before : first.data?.before;
  const held = earlier.rows.length + (first.data?.rows.length ?? 0);
  const full = held >= MAX_STORED;
  const rows = useMemo(
    () => [...earlier.rows, ...toRows(first.data?.rows ?? [])],
    [earlier.rows, first.data]
  );
  const joined = useMemo(() => rows.map((r) => r.message).join("\n"), [rows]);
  // The log opens at its end, where a build fails; an older page keeps the
  // lines on screen where they were. Only the lines in view are drawn.
  const scroller = useRef<HTMLDivElement>(null);
  const list = useVirtualRows({
    rows,
    keyOf: (r) => r.key,
    scroller,
    estimate: ROW,
    newest: "end"
  });
  const loaded = first.data != null;
  const { virtualizer } = list;
  useEffect(() => {
    if (loaded) virtualizer.scrollToEnd();
  }, [loaded, virtualizer]);
  useEffect(() => {
    if (first.data) onText(joined);
  }, [first.data, joined, onText]);

  const code = historyCode(first.error);
  if (code || (first.error && !first.data)) {
    return (
      <div className="flex flex-col gap-2">
        <p className="text-xs text-ink-muted">
          This log was longer than 1 MB: Meridian keeps its end, below.
        </p>
        {code === "unavailable" ? (
          <HistoryUnavailable />
        ) : (
          <p className="text-xs text-ink-muted">
            Meridian couldn&apos;t read the stored lines.
          </p>
        )}
        <Log text={log} follow />
      </div>
    );
  }
  if (!first.data) return <Spinner />;
  if (!rows.length) {
    return (
      <div className="flex flex-col gap-2">
        <p className="text-xs text-ink-muted">
          This log was longer than 1 MB, and none of it was stored: Meridian
          keeps its end, below.
        </p>
        <Log text={log} follow />
      </div>
    );
  }

  const loadOlder = async () => {
    if (!before) return;
    setEarlier((e) => ({ ...e, state: "loading" }));
    try {
      const page = await client.fetchQuery({
        ...queries.runQuery(projectId, {
          ...filters,
          from: range.from,
          to: range.to,
          before,
          limit: PAGE
        }),
        staleTime: Infinity
      });
      setEarlier((e) => ({
        rows: [...toRows(page.rows), ...e.rows],
        before: page.before,
        state: "idle"
      }));
    } catch {
      setEarlier((e) => ({ ...e, state: "failed" }));
    }
  };

  return (
    <div className="flex flex-col gap-2">
      <p className="text-xs text-ink-muted">
        This log was longer than 1 MB, so Meridian kept only its end. These
        lines are the stored copy.
      </p>
      <div
        ref={scroller}
        role="log"
        aria-label="Build log"
        aria-live="off"
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling log must take focus so the keyboard can scroll it
        tabIndex={0}
        className={box}
      >
        <OlderBar
          state={earlier.state}
          more={before != null && !full}
          onLoad={() => void loadOlder()}
          note={
            before && full
              ? `The page stops at the last ${pluralize(rows.length, "line")}.`
              : before
                ? `${pluralize(rows.length, "line")} shown, ${formatNumber(PAGE)} a page from the end`
                : `All ${pluralize(rows.length, "stored line")}`
          }
        >
          {before && full && (
            <ExplorerLink href={explorerHref(projectId, filters, "30d")} />
          )}
        </OlderBar>
        <Rows list={list}>
          {list.items.map((item) => {
            const r = rows[item.index];
            if (!r) return null;
            return (
              <div
                key={item.key}
                ref={list.measure}
                data-index={item.index}
                className={cx(
                  "flex gap-3 px-3.5 hover:bg-raised",
                  lineTone(r.message)
                )}
              >
                <time
                  className="shrink-0 text-ink-faint select-none"
                  dateTime={r.ts}
                  data-tooltip={r.ts}
                >
                  {clockSeconds(r.ms)}
                </time>
                <span className="min-w-0 wrap-anywhere whitespace-pre-wrap">
                  {r.message}
                </span>
              </div>
            );
          })}
        </Rows>
      </div>
    </div>
  );
};
