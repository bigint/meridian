"use client";

import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  memo,
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState
} from "react";
import { historyCode } from "@/components/charts/history-state";
import type { Filters } from "@/components/explorer/filters";
import { Icon } from "@/components/icon";
import { Spinner } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Appear } from "@/components/ui/reveal";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import type { Batch } from "@/lib/logs/book";
import { formatNumber, pluralize } from "@/lib/text";
import { clockSeconds } from "@/lib/time";
import { useLive } from "@/lib/use-live";
import { ContainerChips } from "./container-chips";
import { LogLine } from "./log-line";
import { type Filter, Ledger, MAX_ROWS, matches, type Row } from "./model";
import { OlderBar, type OlderState } from "./older-bar";
import { Toolbar } from "./toolbar";
import { useCatchUp } from "./use-catch-up";

type LogView = components["schemas"]["LogView"];

// Where the stored rows stand: none asked for, on their way, read, or not
// to be had (stored history not answering, another failure).
type HistoryMode = "none" | "loading" | "stored" | "unavailable" | "error";

type Counts = {
  shown: number;
  total: number;
  stored: number;
  live: number;
};

const PAGE = 500; // stored rows a page
const QUEUE_MAX = 5000; // live lines held while the stored rows load
const DRAW_EVERY = 200; // ms between draws of live lines, so a busy container can't hold the page
const SPAN = 30 * 86_400; // seconds of stored rows asked for; the server shortens it to what it keeps
const NEAR_BOTTOM = 4; // px from the end that still counts as the end
const NEAR_TOP = 48; // px from the start that loads older rows

// A logs view: the newest stored rows of history's query, older ones as the
// reader scrolls up, then the lines /live streams. With history null (or
// off) it is live only. chart sits under the toolbar while history can be
// read; foot says what the lines are.
export const LogStream = (props: {
  view: LogView;
  name: string;
  history: { projectId: number; filters: Filters } | null;
  containers?: boolean;
  explorer?: string;
  chart?: React.ReactNode;
  foot: (counts: Counts, mode: HistoryMode) => React.ReactNode;
}) => {
  // A different stream or grant starts over, and so does jumping back to
  // the newest after the window gave way at that end.
  const [generation, setGeneration] = useState(0);
  return (
    <Stream
      key={`${props.view.stream}:${props.view.grant}:${generation}`}
      {...props}
      restart={() => setGeneration((g) => g + 1)}
    />
  );
};

const Stream = ({
  view,
  name,
  history,
  containers = false,
  explorer,
  chart,
  foot,
  restart
}: {
  view: LogView;
  name: string;
  history: { projectId: number; filters: Filters } | null;
  containers?: boolean;
  explorer?: string;
  chart?: React.ReactNode;
  foot: (counts: Counts, mode: HistoryMode) => React.ReactNode;
  restart: () => void;
}) => {
  // The ledger changes in place; version moves each time it does, and is
  // what the rows drawn are worked out again on.
  const [ledger] = useState(() => new Ledger(view.sources, view.targets));
  const [version, setVersion] = useState(0);
  const redraw = useCallback(() => setVersion((v) => v + 1), []);
  const [range] = useState(() => {
    const to = Math.ceil(Date.now() / 1000) + 1;
    return { from: to - SPAN, to };
  });
  const [query, setQuery] = useState("");
  const [level, setLevel] = useState<Filter["level"]>("all");
  const [stream, setStream] = useState<Filter["stream"]>("both");
  const [hidden, setHidden] = useState<ReadonlySet<string>>(new Set());
  const [wrap, setWrap] = useState(false);
  const [follow, setFollow] = useState(true);
  const [unseen, setUnseen] = useState(0);
  const [open, setOpen] = useState<ReadonlySet<number>>(new Set());
  const [lastActivity, setLastActivity] = useState<number | null>(null);
  const [connectedAt, setConnectedAt] = useState<number | null>(null);
  // Whether rows older than every stored row held can be read.
  const [more, setMore] = useState(false);
  const [older, setOlder] = useState<OlderState>("idle");
  // Live lines let go while the stored rows loaded, past QUEUE_MAX.
  const [skipped, setSkipped] = useState(0);

  const deferredQuery = useDeferredValue(query.toLowerCase());
  const filter: Filter = useMemo(
    () => ({ query: deferredQuery, level, stream, hidden }),
    [deferredQuery, level, stream, hidden]
  );

  const projectId = history?.projectId ?? 0;
  const filters: Filters = history?.filters ?? { source: "logs" };
  const first = useQuery({
    ...queries.runQuery(projectId, {
      ...filters,
      from: range.from,
      to: range.to,
      limit: PAGE,
      histogram: false
    }),
    enabled: history != null,
    staleTime: Infinity,
    refetchOnWindowFocus: false
  });
  const mode: HistoryMode = !history
    ? "none"
    : historyCode(first.error) === "unavailable"
      ? "unavailable"
      : first.error
        ? "error"
        : first.data
          ? "stored"
          : "loading";

  const scroller = useRef<HTMLDivElement>(null);
  // What the batch handler, outside render, needs of the latest render.
  const latest = useRef({ filter, follow });
  useEffect(() => {
    latest.current = { filter, follow };
  });

  // The row at the top of the view, and how far below the top it sits:
  // whatever is added or let go, it stays where it was.
  const anchor = useRef<{ id: number; offset: number } | null>(null);
  const capture = useCallback(() => {
    const el = scroller.current;
    if (!el || anchor.current) return;
    const top = el.getBoundingClientRect().top;
    const items = el.querySelectorAll<HTMLElement>("[data-row]");
    let lo = 0;
    let hi = items.length - 1;
    let found: HTMLElement | null = null;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const item = items[mid];
      if (!item) break;
      if (item.getBoundingClientRect().bottom > top) {
        found = item;
        hi = mid - 1;
      } else lo = mid + 1;
    }
    if (found)
      anchor.current = {
        id: Number(found.dataset.row),
        offset: found.getBoundingClientRect().top - top
      };
  }, []);

  // Keeps the rows to MAX_ROWS from the end the reader is away from.
  const bound = useCallback(() => {
    if (ledger.rows.length <= MAX_ROWS) return;
    if (latest.current.follow) {
      if (ledger.trimOldest()) setMore(true);
    } else ledger.trimNewest();
  }, [ledger]);

  const catchUp = useCatchUp({
    ledger,
    history,
    following: () => latest.current.follow,
    capture,
    changed: () => {
      bound();
      redraw();
    },
    drawn: () => draw()
  });

  // Live batches are drawn together, DRAW_EVERY ms apart, and only once
  // the stored rows are in: a live line is checked against them first.
  // While the stored rows load (or catch up after a reconnect) the batches
  // queue, at most QUEUE_MAX lines; past that the oldest go, and the page
  // says so.
  const queue = useRef<{
    batches: Batch[];
    lines: number;
    frame: ReturnType<typeof setTimeout> | null;
  }>({ batches: [], lines: 0, frame: null });
  const draw = useCallback(() => {
    const q = queue.current;
    q.frame = null;
    if (!catchUp.ready()) return;
    const batches = q.batches;
    q.batches = [];
    q.lines = 0;
    if (!latest.current.follow) capture();
    let visible = 0;
    let active = false;
    const cutBefore = ledger.newerCut;
    for (const batch of batches) {
      const result = ledger.apply(batch);
      active ||= result.active;
      for (const row of result.added) {
        if (matches(row, latest.current.filter)) visible++;
        if (!row.notice && !row.stored) catchUp.seen(row);
      }
    }
    bound();
    if (active) setLastActivity(Date.now());
    if (!latest.current.follow && visible) setUnseen((n) => n + visible);
    if (ledger.newerCut !== cutBefore) setUnseen(0);
    redraw();
  }, [ledger, capture, bound, redraw, catchUp]);

  // The first page in, once; or no stored rows to wait for.
  const settled = useRef(false);
  useEffect(() => {
    if (settled.current) return;
    if (mode === "loading") return;
    settled.current = true;
    if (mode === "stored" && first.data) {
      ledger.addStored(first.data.rows, false);
      setMore(first.data.before != null);
      redraw();
      const oldest = ledger.rows.find((row) => !row.notice)?.key;
      catchUp.start(oldest ?? Number.NEGATIVE_INFINITY);
      return;
    }
    catchUp.skip();
    draw();
  }, [mode, first.data, ledger, draw, redraw, catchUp]);

  const status = useLive(
    { stream: view.stream, grant: view.grant },
    (data) => {
      const batch = data as Batch;
      if (!ledger.has(batch.source)) return;
      const q = queue.current;
      q.batches.push(batch);
      q.lines += batch.lines?.length ?? 0;
      if (!catchUp.ready()) {
        let lost = 0;
        while (q.lines > QUEUE_MAX && q.batches.length > 1) {
          const gone = q.batches.shift();
          const n = gone?.lines?.length ?? 0;
          q.lines -= n;
          lost += n;
        }
        if (lost) setSkipped((n) => n + lost);
        return;
      }
      if (q.batches.length > 500) {
        if (q.frame != null) clearTimeout(q.frame);
        draw();
      } else {
        q.frame ??= setTimeout(draw, DRAW_EVERY);
      }
    },
    (changed) => {
      if (changed !== "connected") return;
      setConnectedAt(Date.now());
      catchUp.reconnected();
    }
  );

  useEffect(
    () => () => {
      if (queue.current.frame != null) clearTimeout(queue.current.frame);
    },
    []
  );

  // Older rows go in above; if that takes the rows past MAX_ROWS, the
  // newest give way, and the page says how many.
  const client = useQueryClient();
  const loadOlder = useCallback(async () => {
    const bound = ledger.olderBound();
    if (!history || !bound) return;
    setOlder("loading");
    try {
      const read = (before: string | undefined) =>
        client.fetchQuery({
          ...queries.runQuery(history.projectId, {
            ...history.filters,
            from: range.from,
            // The oldest line's time, not the window's end: the lines held
            // run past the window the page opened with.
            to: bound.to,
            before,
            limit: PAGE,
            histogram: false
          }),
          staleTime: Infinity
        });
      let page = await read(bound.before);
      if (!catchUp.alive()) return;
      capture();
      let added = ledger.addStored(page.rows, true);
      // A page all of rows held already (live twins of a burst in the
      // oldest line's second) adds nothing: page on past it with its
      // cursor, strictly older each time, so paging back never sticks
      // there. Held rows fill at most MAX_ROWS / PAGE pages.
      for (let i = 0; !added && page.before && i <= MAX_ROWS / PAGE; i++) {
        page = await read(page.before);
        if (!catchUp.alive()) return;
        added = ledger.addStored(page.rows, true);
      }
      if (ledger.rows.length > MAX_ROWS) {
        latest.current.follow = false;
        setFollow(false);
        ledger.trimNewest();
        setUnseen(0);
      }
      setMore(page.before != null);
      setOlder("idle");
      redraw();
    } catch {
      setOlder("failed");
    }
  }, [client, history, ledger, range, capture, redraw, catchUp]);

  // What is drawn, worked out again only when the ledger or the filter
  // changes: the rows the filter lets through, the counts by level, and the
  // first live row after the stored ones.
  // biome-ignore lint/correctness/useExhaustiveDependencies: the ledger changes in place; version says when
  const drawn = useMemo(() => {
    const counts = { all: 0, error: 0, warn: 0 };
    let stored = 0;
    for (const row of ledger.rows) {
      if (row.notice) continue;
      counts.all++;
      if (row.level === "error") counts.error++;
      if (row.level === "warn") counts.warn++;
      if (row.stored) stored++;
    }
    const shown = ledger.rows.filter((row) => matches(row, filter));
    let storedShown = 0;
    let firstLive: Row | undefined;
    for (const row of shown) {
      if (row.stored) storedShown++;
      else if (!row.notice) firstLive ??= row;
    }
    return { counts, stored, shown, storedShown, firstLive };
  }, [ledger, version, filter]);
  const { counts, stored, shown, storedShown } = drawn;
  const firstLive =
    mode === "stored" && stored > 0 ? drawn.firstLive : undefined;

  const toBottom = useCallback(() => {
    const el = scroller.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, []);

  // After rows went in or out (or the view changed shape): the row at the
  // top stays where it was, or, following, the view stays at the end.
  // biome-ignore lint/correctness/useExhaustiveDependencies: these are what change the rows' place; nothing else moves them
  useLayoutEffect(() => {
    const el = scroller.current;
    const at = anchor.current;
    anchor.current = null;
    if (el && at) {
      const item = el.querySelector<HTMLElement>(`[data-row="${at.id}"]`);
      if (item)
        el.scrollTop +=
          item.getBoundingClientRect().top -
          el.getBoundingClientRect().top -
          at.offset;
    } else if (follow) {
      toBottom();
    }
  }, [shown, follow, wrap, open, mode, more, older, toBottom]);

  // Back to the newest: after the window gave way there, that is a fresh
  // start (the newest stored rows, a catch-up, then live).
  const changeFollow = (following: boolean) => {
    if (following && ledger.newerCut > 0) {
      restart();
      return;
    }
    setFollow(following);
    if (following) setUnseen(0);
  };

  const scrolled = () => {
    const el = scroller.current;
    if (!el) return;
    const atEnd =
      el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM;
    // At the end of a window cut at its newest end, only the button or
    // Follow starts over.
    if (atEnd !== follow && !(atEnd && ledger.newerCut > 0))
      changeFollow(atEnd);
    if (el.scrollTop < NEAR_TOP && more && older === "idle") void loadOlder();
  };

  const toggle = useCallback((id: number) => {
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });
    if (latest.current.follow) setFollow(false);
  }, []);

  const toggleOrigin = useCallback((key: string) => {
    setHidden((off) => {
      const next = new Set(off);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  }, []);

  const origins = [...ledger.origins.values()];
  const multi = origins.length > 1;
  const keeps = mode === "stored" || mode === "loading";
  const shownNote = [
    `${pluralize(shown.length, "line")} shown`,
    keeps &&
      `${formatNumber(storedShown)} stored, ${formatNumber(shown.length - storedShown)} live`,
    deferredQuery && `${formatNumber(shown.length)} match “${query.trim()}”`
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div className="flex flex-col gap-4">
      <Toolbar
        query={query}
        onQuery={setQuery}
        level={level}
        onLevel={setLevel}
        counts={counts}
        stream={stream}
        onStream={setStream}
        history={history ? { keeps } : null}
        page={PAGE}
        explorer={explorer}
        wrap={wrap}
        onWrap={() => setWrap((w) => !w)}
        follow={follow}
        onFollow={() => changeFollow(!follow)}
        live={{
          status,
          unavailable: ledger.unavailable(),
          heard: Math.max(lastActivity ?? 0, connectedAt ?? 0)
        }}
      />

      {skipped > 0 && (
        <p className="text-xs text-ink-muted">
          {pluralize(skipped, "live line")} came in while the stored lines
          loaded and {skipped === 1 ? "wasn't" : "weren't"} kept.
          {keeps ? " The catch-up reads back what was stored." : ""}
        </p>
      )}
      {history && chart}

      <div className="flex flex-col gap-2.5">
        {containers && (
          <ContainerChips
            origins={origins}
            hidden={hidden}
            onToggle={toggleOrigin}
            note={shownNote}
          />
        )}

        <div
          className="group relative"
          data-logs=""
          data-wrap={wrap ? "" : undefined}
        >
          <div
            className="h-[62svh] min-h-80 overflow-auto overscroll-contain rounded-card border border-line bg-surface py-2 font-mono text-xs/5"
            role="log"
            aria-label={`${name} logs`}
            aria-live="off"
            // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling log must take focus so the keyboard can scroll it
            tabIndex={0}
            ref={scroller}
            onScroll={scrolled}
          >
            {mode === "loading" && <Spinner />}
            {mode === "stored" && (
              <OlderBar
                state={older}
                more={more}
                onLoad={() => void loadOlder()}
                note={
                  more
                    ? ledger.olderCut > 0
                      ? `Scrolling up loads older lines · the page holds ${formatNumber(MAX_ROWS)} lines, so older ones were let go and load again`
                      : `Scrolling up loads older lines · the newest ${PAGE} stored lines come first`
                    : stored > 0
                      ? "The oldest stored line for this query is above."
                      : "No lines are stored for this query yet."
                }
              />
            )}
            <div className="w-max min-w-full group-data-wrap:w-auto">
              {shown.map((row) => (
                <StreamRow
                  key={row.id}
                  row={row}
                  first={row === firstLive}
                  query={deferredQuery}
                  multi={multi}
                  open={open.has(row.id)}
                  onToggle={toggle}
                />
              ))}
            </div>
            {mode !== "loading" && shown.length === 0 && (
              <p className="p-6 text-center font-sans text-sm text-ink-muted">
                {ledger.rows.length
                  ? "No lines match."
                  : "No lines yet. New output from the container appears here."}
              </p>
            )}
          </div>
          <Appear
            show={!(ledger.newerCut === 0 && (follow || unseen === 0))}
            className="absolute inset-x-0 bottom-3 mx-auto w-fit rounded-md shadow-lg"
          >
            <Button
              type="button"
              size="small"
              onClick={() => changeFollow(true)}
            >
              <Icon name="download" />
              {ledger.newerCut > 0
                ? `${formatNumber(ledger.newerCut)}${ledger.newerMore ? "+" : ""} newer line${ledger.newerCut === 1 && !ledger.newerMore ? "" : "s"} not shown · Jump to latest`
                : `${pluralize(unseen, "new line")} · Jump to latest`}
            </Button>
          </Appear>
        </div>
        <span className="text-xs text-ink-muted">
          {foot(
            {
              shown: shown.length,
              total: counts.all,
              stored,
              live: counts.all - stored
            },
            mode
          )}
        </span>
      </div>
    </div>
  );
};

// One row as the stream draws it, with the divider above the first live
// line. Memoized: a draw renders only the rows that changed.
const StreamRow = memo(
  ({
    row,
    first,
    query,
    multi,
    open,
    onToggle
  }: {
    row: Row;
    // The first live row after the stored ones.
    first: boolean;
    query: string;
    multi: boolean;
    open: boolean;
    onToggle: (id: number) => void;
  }) => {
    return (
      <div data-row={row.id}>
        {first && (
          <div className="flex items-center gap-2.5 px-3.5 py-1.5 font-sans font-medium text-ok">
            <span className="h-px flex-1 bg-ok-line" />
            <span className="size-2 rounded-full bg-ok" aria-hidden="true" />
            Live from {clockSeconds(row.key)} UTC
            <span className="h-px flex-1 bg-ok-line" />
          </div>
        )}
        <LogLine
          row={row}
          query={query}
          multi={multi}
          open={open}
          onToggle={onToggle}
        />
      </div>
    );
  }
);
