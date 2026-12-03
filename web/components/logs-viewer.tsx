"use client";

import {
  Fragment,
  memo,
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useRef,
  useState
} from "react";
import { Button } from "@/components/ui/button";
import { LivePill, type LiveTone } from "@/components/ui/live-pill";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import {
  type Batch,
  type Filter,
  LogBook,
  type LogRecord,
  MAX_LINES,
  matches,
  type Notice
} from "@/lib/logs/book";
import { markRuns, matchRanges } from "@/lib/logs/highlight";
import { clock } from "@/lib/logs/time";
import { useLive } from "@/lib/use-live";

type LogView = components["schemas"]["LogView"];

const WAITING_AFTER = 10_000; // ms without anything from the agents
const NEAR_BOTTOM = 4; // px from the end that still counts as the end

type State = "rejected" | "connecting" | "live" | "waiting" | "unavailable";

const STATUS: Record<State, string> = {
  rejected: "Stopped: reload the page to keep reading",
  connecting: "Connecting…",
  live: "Live",
  waiting: "Waiting for new lines",
  unavailable: "Not streaming"
};

const TONE: Record<State, LiveTone> = {
  rejected: "stopped",
  connecting: "quiet",
  live: "live",
  waiting: "quiet",
  unavailable: "stopped"
};

const STREAMS: [string, Filter["stream"]][] = [
  ["Both", "both"],
  ["stdout", "out"],
  ["stderr", "err"]
];

const plural = (count: number, word: string) =>
  `${count.toLocaleString("en-US")} ${word}${count === 1 ? "" : "s"}`;

// The last 200 lines of each container and the new ones as they come, from
// /live. Nothing is stored: leave the page and the lines are gone. streams
// false hides the stdout/stderr switch, as on the traffic pages.
export function LogsViewer(props: {
  view: LogView;
  empty?: string;
  streams?: boolean;
}) {
  // A different stream or grant starts over with an empty book.
  return <Viewer key={`${props.view.stream}:${props.view.grant}`} {...props} />;
}

function Viewer({
  view,
  empty = "No lines yet. New output from the container appears here.",
  streams = true
}: {
  view: LogView;
  empty?: string;
  streams?: boolean;
}) {
  const [book] = useState(() => new LogBook(view.sources, view.targets));
  // Bumped once a frame's batches are in the book, to draw them.
  const [, setVersion] = useState(0);
  const [query, setQuery] = useState("");
  const [stream, setStream] = useState<Filter["stream"]>("both");
  const [hidden, setHidden] = useState<ReadonlySet<number>>(new Set());
  const [wrap, setWrap] = useState(true);
  const [follow, setFollow] = useState(true);
  const [unseen, setUnseen] = useState(0);
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(new Set());
  const [lastActivity, setLastActivity] = useState<number | null>(null);
  const [now, setNow] = useState<number | null>(null);

  // Typing in the filter stays quick; the rows catch up.
  const deferredQuery = useDeferredValue(query.toLowerCase());
  const filter: Filter = { query: deferredQuery, stream, hidden };

  const root = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  // What the batch handler, outside render, needs of the latest render.
  const latest = useRef({ filter, follow, expanded });
  useEffect(() => {
    latest.current = { filter, follow, expanded };
  });

  // Batches wait for the next frame. A tab nobody looks at never gets one,
  // so once what waits is more than the page keeps, it is drawn at once.
  const queue = useRef<{
    batches: Batch[];
    lines: number;
    frame: number | null;
  }>({
    batches: [],
    lines: 0,
    frame: null
  });
  const draw = useCallback(() => {
    const q = queue.current;
    const batches = q.batches;
    q.batches = [];
    q.lines = 0;
    q.frame = null;

    let visible = 0;
    let active = false;
    for (const batch of batches) {
      const result = book.apply(batch);
      active ||= result.active;
      for (const record of result.added)
        if (matches(record, latest.current.filter)) visible++;
    }
    book.trim();

    if (active) setLastActivity(Date.now());
    if (!latest.current.follow && visible) setUnseen((n) => n + visible);
    setVersion((v) => v + 1);
  }, [book]);

  // Connecting counts as hearing from the agents: the wait starts there.
  const [connectedAt, setConnectedAt] = useState<number | null>(null);
  const status = useLive(
    { stream: view.stream, grant: view.grant },
    (data) => {
      const batch = data as Batch;
      if (!book.sources.has(batch.source)) return;
      const q = queue.current;
      q.batches.push(batch);
      q.lines += batch.lines?.length ?? 0;
      if (q.lines > MAX_LINES) {
        if (q.frame != null) cancelAnimationFrame(q.frame);
        draw();
      } else {
        q.frame ??= requestAnimationFrame(draw);
      }
    },
    (changed) => {
      if (changed === "connected") setConnectedAt(Date.now());
    }
  );

  useEffect(
    () => () => {
      if (queue.current.frame != null)
        cancelAnimationFrame(queue.current.frame);
    },
    []
  );

  // Ticks each second so "live" turns "waiting" when the agents go quiet.
  // Null until mounted, so the server's render and the first client render
  // agree.
  useEffect(() => {
    const tick = () => setNow(Date.now());
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  }, []);

  // The source column is as wide as the longest label. Set through the DOM:
  // the CSP allows no style attribute.
  useEffect(() => {
    const longest = Math.max(...view.sources.map((s) => s.label.length));
    root.current?.style.setProperty(
      "--source-width",
      `calc(${longest}ch + 1.25rem)`
    );
  }, [view.sources]);

  const toBottom = useCallback(() => {
    const el = scroller.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  // While following, every change to what's drawn ends at the newest line.
  useLayoutEffect(() => {
    if (follow) toBottom();
  });

  const changeFollow = (following: boolean) => {
    setFollow(following);
    if (following) setUnseen(0);
  };

  // Scrolling up lets go of the end; getting back to it picks it up again.
  const scrolled = () => {
    const el = scroller.current;
    if (!el) return;
    const atEnd =
      el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM;
    if (atEnd !== follow) changeFollow(atEnd);
  };

  // A structured line opens to its whole object, and closes again. Reading
  // one line stops following, so it isn't scrolled away.
  const toggle = useCallback((id: number) => {
    const opening = !latest.current.expanded.has(id);
    if (opening && latest.current.follow) setFollow(false);
    setExpanded((open) => {
      const next = new Set(open);
      if (opening) next.add(id);
      else next.delete(id);
      return next;
    });
  }, []);

  const clear = () => {
    book.clear();
    setExpanded(new Set());
    setUnseen(0);
    setVersion((v) => v + 1);
  };

  const multi = view.sources.length > 1;
  const lines = book.lines;
  let shown = 0;
  const rows = lines.map((record) => {
    const visible = matches(record, filter);
    if (visible) shown++;
    return (
      <Line
        key={record.id}
        record={record}
        visible={visible}
        query={visible ? deferredQuery : ""}
        multi={multi}
        expanded={expanded.has(record.id)}
        onToggle={toggle}
      />
    );
  });

  const heard = Math.max(lastActivity ?? 0, connectedAt ?? 0);
  const state: State =
    status === "rejected"
      ? "rejected"
      : status !== "connected"
        ? "connecting"
        : book.unavailable()
          ? "unavailable"
          : now != null && now - heard > WAITING_AFTER
            ? "waiting"
            : "live";

  // The viewer fills the page below its header (the logs exception in
  // app.css sizes #main), and its scroller takes what the bars leave.
  // data-multi and data-wrap reach the lines through the group.
  return (
    <div
      className="group relative flex min-h-0 flex-1 flex-col overflow-hidden rounded-lg border border-line bg-canvas"
      ref={root}
      data-logs=""
      data-wide=""
      data-multi={multi ? "" : undefined}
      data-wrap={wrap ? "" : undefined}
    >
      <div className={cx(bar, "justify-between")}>
        <div className="flex flex-wrap items-center gap-2">
          <input
            type="search"
            name="log_filter"
            placeholder="Filter lines"
            autoComplete="off"
            className="h-7 w-56 text-xs"
            aria-label="Filter lines"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          {streams && (
            <Segmented role="group" aria-label="Streams">
              {STREAMS.map(([label, value]) => (
                <button
                  key={value}
                  type="button"
                  className={segmentClass()}
                  aria-pressed={stream === value}
                  onClick={() => setStream(value)}
                >
                  {label}
                </button>
              ))}
            </Segmented>
          )}
          <Button
            type="button"
            size="small"
            pressed={wrap}
            onClick={() => setWrap((w) => !w)}
          >
            Wrap
          </Button>
          <Button
            type="button"
            size="small"
            pressed={follow}
            onClick={() => changeFollow(!follow)}
          >
            Follow
          </Button>
          <Button type="button" size="small" onClick={clear}>
            Clear
          </Button>
        </div>
        <LivePill tone={TONE[state]}>{STATUS[state]}</LivePill>
      </div>

      {multi && (
        // biome-ignore lint/a11y/useSemanticElements: a group of toggle buttons outside any form, so not a fieldset
        <div className={bar} role="group" aria-label="Containers">
          {view.sources.map((source) => (
            <button
              key={source.id}
              type="button"
              className={chip}
              aria-pressed={!hidden.has(source.id)}
              data-tooltip={source.title}
              data-tone={source.tone}
              onClick={() =>
                setHidden((off) => {
                  const next = new Set(off);
                  if (!next.delete(source.id)) next.add(source.id);
                  return next;
                })
              }
            >
              {source.label}
            </button>
          ))}
        </div>
      )}

      <div
        className="min-h-0 flex-1 overflow-auto overscroll-contain font-mono text-xs/normal"
        role="log"
        aria-label="Container logs"
        aria-live="off"
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling log must take focus so the keyboard can scroll it
        tabIndex={0}
        ref={scroller}
        onScroll={scrolled}
      >
        <div className="w-max min-w-full py-1 group-data-wrap:w-auto">
          {rows}
        </div>
        <p
          className="p-6 text-center font-sans text-sm text-ink-muted"
          hidden={shown > 0}
        >
          {lines.length ? "No lines match." : empty}
        </p>
      </div>

      <div
        className="absolute inset-x-0 bottom-4 mx-auto w-fit rounded-md shadow-lg"
        hidden={follow || unseen === 0}
      >
        <Button
          type="button"
          variant="primary"
          size="small"
          onClick={() => changeFollow(true)}
        >
          {plural(unseen, "new line")}, jump to latest
        </Button>
      </div>
    </div>
  );
}

// The toolbar and the containers' row.
const bar =
  "flex flex-wrap items-center gap-2 border-b border-line bg-surface px-3 py-2";

// A container's colour: --tone is set per data-tone by the logs exception in
// app.css.
const tone =
  "inline-flex min-w-0 items-center rounded-full bg-(--tone)/14 font-mono text-xs/5 whitespace-nowrap text-(--tone)";

// A container you can hide: struck through and grey while off.
const chip = cx(
  tone,
  "cursor-pointer gap-1 border border-(--tone)/35 ps-1.5 pe-2 before:size-2 before:rounded-full before:bg-current",
  "aria-[pressed=false]:border-line aria-[pressed=false]:bg-transparent aria-[pressed=false]:text-ink-faint aria-[pressed=false]:line-through aria-[pressed=false]:before:bg-transparent aria-[pressed=false]:before:inset-ring"
);

// What the viewer says itself (lines skipped, a container that stopped, logs
// that are off) is quieter than the container's own lines.
const notice: Record<Notice | "none", string> = {
  none: "text-ink",
  off: "font-sans text-xs text-warn italic",
  refused: "font-sans text-xs text-warn italic",
  dropped: "font-sans text-xs text-ink-muted italic",
  ended: "font-sans text-xs text-ink-muted italic"
};

// One row. Memoized: a new batch draws only the rows it adds, and typing in
// the filter redraws only the rows it shows or hides.
const Line = memo(function Line({
  record,
  visible,
  query,
  multi,
  expanded,
  onToggle
}: {
  record: LogRecord;
  visible: boolean;
  query: string;
  multi: boolean;
  expanded: boolean;
  onToggle: (id: number) => void;
}) {
  const json = record.pretty != null;
  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: clicking a JSON line toggles it; the open object is also selectable text
    // biome-ignore lint/a11y/noNoninteractiveElementInteractions: as above
    // biome-ignore lint/a11y/useKeyWithClickEvents: as above; there is no keyboard toggle yet
    // biome-ignore lint/a11y/useAriaPropsSupportedByRole: aria-expanded says whether a JSON line is open
    <div
      className={cx(
        "group/line grid gap-x-3 border-s-2 border-transparent px-3 hover:bg-surface data-[stream=err]:border-bad",
        json && "cursor-pointer"
      )}
      data-log-line=""
      hidden={!visible}
      data-stream={record.stream}
      aria-expanded={json ? expanded : undefined}
      onClick={
        json
          ? (e) => {
              // Selecting text, or clicking in the open object, isn't a toggle.
              if ((e.target as Element).closest("[data-json]")) return;
              if (window.getSelection()?.toString()) return;
              onToggle(record.id);
            }
          : undefined
      }
    >
      <time
        className="text-ink-faint tabular-nums select-none"
        data-tooltip={record.title}
      >
        {clock(record.key)}
      </time>
      {multi && (
        <span
          className={cx(
            tone,
            "max-w-full self-start justify-self-start overflow-hidden px-2 text-ellipsis select-none"
          )}
          data-tone={record.source.tone}
          data-tooltip={record.source.title}
        >
          {record.source.label}
        </span>
      )}
      <span
        className={cx(
          "min-w-0 whitespace-pre group-data-wrap:wrap-anywhere group-data-wrap:whitespace-pre-wrap",
          notice[record.notice ?? "none"]
        )}
      >
        <Text record={record} query={query} />
      </span>
      {json && expanded && (
        <pre
          className="-col-start-2 -col-end-1 mt-1 mb-2 cursor-text rounded-md border border-line bg-surface px-3 py-2 wrap-anywhere whitespace-pre-wrap text-ink-muted"
          data-json=""
        >
          {record.pretty}
        </pre>
      )}
    </div>
  );
});

// The message's runs, the filter's matches marked. Text only ever reaches the
// page as React text, never as markup.
function Text({ record, query }: { record: LogRecord; query: string }) {
  const ranges = query ? matchRanges(record.lower, query) : [];
  const { segments } = record;
  const only = segments.length === 1 ? segments[0] : undefined;
  if (!ranges.length && only && !only.classes.length) return only.text;
  return markRuns(segments, ranges).map((run, i) => {
    const parts = run.parts.map((part, j) =>
      part.mark ? (
        // biome-ignore lint/suspicious/noArrayIndexKey: a line's runs are fixed once parsed
        <mark key={j} className="rounded-xs text-inherit">
          {part.text}
        </mark>
      ) : (
        part.text
      )
    );
    // biome-ignore lint/suspicious/noArrayIndexKey: a line's runs are fixed once parsed
    if (!run.classes.length) return <Fragment key={i}>{parts}</Fragment>;
    const ansi = run.classes.find((c) => /^ansi-\d+$/.test(c));
    return (
      <span
        // biome-ignore lint/suspicious/noArrayIndexKey: a line's runs are fixed once parsed
        key={i}
        className={runClass(run.classes)}
        data-ansi={ansi?.slice("ansi-".length)}
      >
        {parts}
      </span>
    );
  });
}

// A run's classes (lib/logs/ansi.ts and structured.ts name them) as
// utilities. A toned value drops the plain value's colour, so the two never
// fight; ANSI colours are data-ansi, the logs exception in app.css.
const SEGMENT: Record<string, string> = {
  "json-level":
    "me-0.5 inline-block min-w-9 rounded-sm px-1 text-center font-semibold",
  "json-level--bad": "bg-bad-soft text-bad",
  "json-level--warn": "bg-warn-soft text-warn",
  "json-level--info": "bg-info-soft text-info",
  "json-level--ok": "bg-ok-soft text-ok",
  "json-level--quiet": "bg-raised text-ink-muted",
  "json-message": "font-medium text-ink",
  "json-key": "text-ink-faint",
  "json-value": "text-ink-muted",
  "json-value--warn": "text-warn",
  "json-value--bad": "text-bad",
  // An open line shows its whole object, so "+n more" steps aside.
  "json-more": "text-ink-faint italic group-aria-expanded/line:invisible",
  "ansi-bold": "font-bold",
  "ansi-dim": "opacity-60",
  "ansi-italic": "italic",
  "ansi-underline": "underline"
};

function runClass(classes: readonly string[]): string {
  const toned = classes.some((c) => c.startsWith("json-value--"));
  return cx(
    ...classes.map((c) => (toned && c === "json-value" ? null : SEGMENT[c]))
  );
}
