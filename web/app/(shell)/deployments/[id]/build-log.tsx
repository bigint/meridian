"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  HistoryOff,
  HistoryUnavailable,
  historyCode
} from "@/components/charts/history-state";
import { card, cardHead } from "@/components/deployment/summary";
import { Icon } from "@/components/icon";
import { stamp, utcClock } from "@/components/logs/model";
import { ExplorerLink, explorerHref } from "@/components/logs/parts";
import { Spinner } from "@/components/pending";
import type { Deployment } from "@/components/service/deployment";
import { Button } from "@/components/ui/button";
import { LivePill } from "@/components/ui/live-pill";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { useLive } from "@/lib/use-live";

const PAGE = 1000; // stored lines a page
const MAX_STORED = 10_000; // stored lines the page holds; the explorer has the rest
const MAX_LIVE = 1 << 20; // characters a build's live log keeps, as Meridian keeps 1 MiB
const lineCount = (text: string) =>
  text ? text.split("\n").filter(Boolean).length : 0;
const number = (n: number) => n.toLocaleString("en-US");

// A build's log: what Meridian kept, live while it builds. When Meridian's
// copy was cut, the stored rows from ClickHouse stand in for it.
export const BuildLog = ({
  d,
  log,
  truncated,
  building,
  projectId
}: {
  d: Deployment;
  log: string;
  // Meridian kept only the log's last 1 MiB.
  truncated: boolean;
  building: boolean;
  projectId: number;
}) => {
  const cut = !building && truncated;
  const [copied, setCopied] = useState(false);
  const [text, setText] = useState(log);
  const copy = () => {
    void navigator.clipboard.writeText(text).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    });
  };
  return (
    <section className={card} aria-labelledby="h-build-log">
      <div className={cardHead}>
        <span id="h-build-log">Build log</span>
        <span className="inline-flex items-center gap-2">
          <span className="text-xs font-normal text-ink-muted">
            {cut
              ? "cut to its last 1 MiB here"
              : `${number(lineCount(log))} lines`}
          </span>
          <Button
            type="button"
            variant="plain"
            size="small"
            onClick={copy}
            disabled={!text}
          >
            <Icon name={copied ? "copied" : "copy"} />
            {copied ? "Copied" : "Copy log"}
          </Button>
        </span>
      </div>
      <div className="p-4">
        {building ? (
          <LiveLog deploymentId={d.id} log={log} onText={setText} />
        ) : cut ? (
          <Stored d={d} log={log} projectId={projectId} onText={setText} />
        ) : (
          <Log text={log} />
        )}
      </div>
    </section>
  );
};

const LiveLog = ({
  deploymentId,
  log,
  onText
}: {
  deploymentId: number;
  log: string;
  onText: (text: string) => void;
}) => {
  // The text as it was when the stream opened; a refresh of the page
  // mustn't add it twice.
  const [start] = useState(log);
  // The whole text so far, its start let go past MAX_LIVE characters (at
  // a line's start), and whether that happened.
  const [built, setBuilt] = useState({ text: start, trimmed: false });
  const status = useLive(
    { stream: "build", deployment_id: deploymentId },
    (data, type) => {
      if (type === "build" && typeof data === "string") {
        setBuilt((was) => {
          const next = was.text + data;
          if (next.length <= MAX_LIVE) return { ...was, text: next };
          const keep = next.slice(-MAX_LIVE);
          const line = keep.indexOf("\n");
          return {
            text: line >= 0 ? keep.slice(line + 1) : keep,
            trimmed: true
          };
        });
      }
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
          The start of this log was let go: the page keeps its last 1 MiB while
          it builds, as Meridian does.
        </p>
      )}
      <Log text={text} follow />
    </div>
  );
};

const box =
  "max-h-[36rem] overflow-auto rounded-tile border border-line bg-surface py-2 font-mono text-xs/5";

// A line's colour: a WARN or an ERROR in it.
const lineTone = (line: string): string | undefined => {
  if (/\b(ERROR|error:|FAILED|failed:)/.test(line)) return "text-bad";
  if (/\b(WARN|WARNING|warn:)/.test(line)) return "text-warn";
  return undefined;
};

const Log = ({ text, follow = false }: { text: string; follow?: boolean }) => {
  const end = useRef<HTMLDivElement>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: new text is what scrolls the log to its end
  useEffect(() => {
    if (follow) end.current?.scrollTo({ top: end.current.scrollHeight });
  }, [text, follow]);
  if (!text)
    return <p className="text-sm text-ink-muted">Nothing logged yet.</p>;
  return (
    <div ref={end} role="log" aria-label="Build log" className={box}>
      <pre className="px-3.5 wrap-anywhere whitespace-pre-wrap">{text}</pre>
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
  projectId: number;
  onText: (text: string) => void;
}) => {
  const query = `build_logs{deployment=${d.id}}`;
  const [range] = useState(() => {
    const from = Math.floor(Date.parse(d.created_at) / 1000) - 60;
    const end = d.finished_at ? Date.parse(d.finished_at) : Date.now();
    return { from, to: Math.ceil(end / 1000) + 60 };
  });
  const first = useQuery({
    ...queries.runQuery(projectId, {
      query,
      from: range.from,
      to: range.to,
      limit: PAGE
    }),
    staleTime: Infinity
  });
  const [earlier, setEarlier] = useState<{
    rows: Row[];
    before?: string;
    state: "idle" | "loading" | "failed";
  }>({ rows: [], state: "idle" });
  const client = useQueryClient();
  const before = earlier.rows.length ? earlier.before : first.data?.before;
  const held = earlier.rows.length + (first.data?.rows.length ?? 0);
  const full = held >= MAX_STORED;
  const rows = [...earlier.rows, ...toRows(first.data?.rows ?? [])];
  const joined = rows.map((r) => r.message).join("\n");
  // The log opens at its end, where a build fails; an older page keeps the
  // lines on screen where they were.
  const scroller = useRef<HTMLDivElement>(null);
  const height = useRef<number | null>(null);
  const loaded = first.data != null;
  // biome-ignore lint/correctness/useExhaustiveDependencies: the rows arriving are what moves the scroll
  useLayoutEffect(() => {
    const box = scroller.current;
    if (!box) return;
    if (height.current == null) box.scrollTop = box.scrollHeight;
    else box.scrollTop += box.scrollHeight - height.current;
    height.current = box.scrollHeight;
  }, [loaded, earlier.rows.length]);
  useEffect(() => {
    if (first.data) onText(joined);
  }, [first.data, joined, onText]);

  const code = historyCode(first.error);
  if (code || (first.error && !first.data)) {
    return (
      <div className="flex flex-col gap-2">
        <p className="text-xs text-ink-muted">
          This log was longer than 1 MiB: Meridian keeps its end, below.
        </p>
        {code === "off" ? (
          <HistoryOff />
        ) : code === "unavailable" ? (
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
          This log was longer than 1 MiB, and ClickHouse kept none of it:
          Meridian keeps its end, below.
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
          query,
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
        This log was longer than 1 MiB, so Meridian kept only its end. These
        lines are the stored copy from ClickHouse.
      </p>
      <div ref={scroller} role="log" aria-label="Build log" className={box}>
        <div className="mb-1 flex flex-wrap items-center justify-center gap-2.5 border-b border-dashed border-line px-3.5 pb-2 font-sans">
          {before && !full ? (
            <Button
              type="button"
              variant="plain"
              size="small"
              disabled={earlier.state === "loading"}
              onClick={() => void loadOlder()}
            >
              <Icon
                name={earlier.state === "loading" ? "spinner" : "upload"}
                className={cx(
                  earlier.state === "loading" && "motion-safe:animate-spin"
                )}
              />
              {earlier.state === "failed" ? "Try again" : "Load older"}
            </Button>
          ) : null}
          <span className="text-xs text-ink-muted">
            {earlier.state === "failed"
              ? "Meridian couldn't load older lines."
              : before && full
                ? `The page stops at the last ${number(rows.length)} lines.`
                : before
                  ? `${number(rows.length)} lines shown, ${number(PAGE)} a page from the end`
                  : `All ${number(rows.length)} stored lines`}
          </span>
          {before && full && (
            <ExplorerLink
              href={explorerHref(
                projectId,
                `build_logs{deployment=${d.id}}`,
                "30d"
              )}
            />
          )}
        </div>
        {rows.map((r) => (
          <div
            key={r.key}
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
              {utcClock(r.ms).slice(0, 8)}
            </time>
            <span className="min-w-0 wrap-anywhere whitespace-pre-wrap">
              {r.message}
            </span>
          </div>
        ))}
      </div>
    </div>
  );
};
