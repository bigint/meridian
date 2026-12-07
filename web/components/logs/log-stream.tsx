import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  memo,
  useCallback,
  useDeferredValue,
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
import { Rows, useRemeasure, useVirtualRows } from "@/components/ui/virtual";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { MAX_ROWS, useTail } from "@/lib/logs/tail";
import { formatNumber, pluralize } from "@/lib/text";
import { clockSeconds } from "@/lib/time";
import { ContainerChips } from "./container-chips";
import { LogLine } from "./log-line";
import { type Filter, matches, type Row, rowsOf } from "./model";
import { OlderBar } from "./older-bar";
import { Toolbar } from "./toolbar";

type LogView = components["schemas"]["LogView"];

// Where the stored rows stand: none asked for, on their way, read, or not
// to be had (stored history not answering, another failure).
type HistoryMode = "none" | "loading" | "stored" | "unavailable" | "error";

type Counts = {
  shown: number;
  total: number;
};

const PAGE = 500; // stored rows a page
const SPAN = 30 * 86_400; // seconds of stored rows asked for; the server shortens it to what it keeps
const NEAR_BOTTOM = 4; // px from the end that still counts as the end
const ROW = 20; // px a line takes before it is measured
const NEAR_TOP = 48; // px from the start that loads older rows

// A logs view: the newest stored rows of history's query, older ones as the
// reader scrolls up, then the lines /live streams. With history null it is
// live only. chart sits under the toolbar while history can be read; foot
// says what the lines are.
export const LogStream = (props: {
  view: LogView;
  name: string;
  history: { projectId: string; filters: Filters } | null;
  containers?: boolean;
  explorer?: string;
  chart?: React.ReactNode;
  foot: (counts: Counts, mode: HistoryMode) => React.ReactNode;
}) => {
  // A different stream or grant starts over.
  return <Stream key={`${props.view.stream}:${props.view.grant}`} {...props} />;
};

const Stream = ({
  view,
  name,
  history,
  containers = false,
  explorer,
  chart,
  foot
}: {
  view: LogView;
  name: string;
  history: { projectId: string; filters: Filters } | null;
  containers?: boolean;
  explorer?: string;
  chart?: React.ReactNode;
  foot: (counts: Counts, mode: HistoryMode) => React.ReactNode;
}) => {
  const [make] = useState(() => rowsOf(view.sources, view.targets));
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
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());

  const deferredQuery = useDeferredValue(query.toLowerCase());
  const filter: Filter = useMemo(
    () => ({ query: deferredQuery, level, stream, hidden }),
    [deferredQuery, level, stream, hidden]
  );

  const projectId = history?.projectId ?? "";
  const filters: Filters = history?.filters ?? { source: "logs" };
  const body = { ...filters, from: range.from, limit: PAGE, histogram: false };
  const first = useQuery({
    ...queries.runQuery(projectId, { ...body, to: range.to }),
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

  const pageOf = useCallback(
    (data: { rows: Record<string, unknown>[]; before?: string | null }) => ({
      rows: data.rows.map(make.stored).filter((row) => row !== null),
      before: data.before
    }),
    [make]
  );
  const firstPage = useMemo(
    () => (first.data ? pageOf(first.data) : undefined),
    [first.data, pageOf]
  );
  const client = useQueryClient();
  const tail = useTail<Row>({
    reset: "",
    first: firstPage,
    older: async (before) =>
      pageOf(
        await client.fetchQuery({
          ...queries.runQuery(projectId, { ...body, to: range.to, before }),
          staleTime: Infinity
        })
      ),
    view,
    parse: make.live,
    keyOf: (row) => row.id,
    atOf: (row) => row.key
  });
  const { rows, more, olderState, loadOlder } = tail;

  // What is drawn, worked out again only when the rows or the filter
  // change: the rows the filter lets through, the counts by level, and the
  // first live row after the stored ones.
  const drawn = useMemo(() => {
    const counts = { all: 0, error: 0, warn: 0 };
    let stored = 0;
    const refused = new Set<string>();
    for (const row of rows) {
      if (row.notice === "refused") refused.add(row.origin.key);
      if (row.notice) continue;
      counts.all++;
      if (row.level === "error") counts.error++;
      if (row.level === "warn") counts.warn++;
      if (row.stored) stored++;
    }
    const shown = rows.filter((row) => matches(row, filter));
    let storedShown = 0;
    let firstLive: Row | undefined;
    for (const row of shown) {
      if (row.stored) storedShown++;
      else if (!row.notice) firstLive ??= row;
    }
    return { counts, stored, refused, shown, storedShown, firstLive };
  }, [rows, filter]);
  const { counts, stored, shown, storedShown } = drawn;
  const firstLive =
    mode === "stored" && stored > 0 ? drawn.firstLive : undefined;

  const origins = [...make.origins.values()];
  const multi = origins.length > 1;

  // Only the lines in view are drawn. Rows going in or out keep the line
  // at the top where it was; following, the view stays at the end.
  const scroller = useRef<HTMLDivElement>(null);
  const list = useVirtualRows({
    rows: shown,
    keyOf: (row) => row.id,
    scroller,
    estimate: ROW,
    newest: "end",
    follow
  });
  // Wrapping, or the origin column coming or going, changes every line's
  // height, also of lines measured out of view.
  useRemeasure(list, wrap, multi);

  const scrolled = () => {
    const el = scroller.current;
    if (!el) return;
    const atEnd =
      el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM;
    if (atEnd !== follow) setFollow(atEnd);
    if (el.scrollTop < NEAR_TOP && more && olderState === "idle")
      void loadOlder();
  };

  const toggle = useCallback((id: string) => {
    setOpen((was) => {
      const next = new Set(was);
      if (!next.delete(id)) next.add(id);
      return next;
    });
    setFollow(false);
  }, []);

  const toggleOrigin = useCallback((key: string) => {
    setHidden((off) => {
      const next = new Set(off);
      if (!next.delete(key)) next.add(key);
      return next;
    });
  }, []);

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
        onFollow={() => setFollow(!follow)}
        live={{
          status: tail.status,
          unavailable:
            view.sources.length > 0 &&
            drawn.refused.size >= view.sources.length,
          heard: tail.heard
        }}
      />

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
            className="h-[62svh] min-h-80 overflow-auto overscroll-contain rounded-card [overflow-anchor:none] border border-line bg-surface py-2 font-mono text-xs/5"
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
                state={olderState}
                more={more}
                onLoad={() => void loadOlder()}
                note={
                  more
                    ? `Scrolling up loads older lines · the newest ${PAGE} stored lines come first`
                    : tail.cut
                      ? `The page holds the newest ${formatNumber(MAX_ROWS)} lines. Open in explorer for older ones.`
                      : stored > 0
                        ? "The oldest stored line for this query is above."
                        : "No lines are stored for this query yet."
                }
              />
            )}
            <Rows
              list={list}
              className="w-max min-w-full group-data-wrap:w-auto"
            >
              {list.items.map((item) => {
                const row = shown[item.index];
                if (!row) return null;
                return (
                  <StreamRow
                    key={item.key}
                    index={item.index}
                    measure={list.measure}
                    row={row}
                    first={row === firstLive}
                    query={deferredQuery}
                    multi={multi}
                    open={open.has(row.id)}
                    onToggle={toggle}
                  />
                );
              })}
            </Rows>
            {mode !== "loading" && shown.length === 0 && (
              <p className="p-6 text-center font-sans text-sm text-ink-muted">
                {rows.length
                  ? "No lines match."
                  : "No lines yet. New output from the container appears here."}
              </p>
            )}
          </div>
          <Appear
            show={!follow}
            className="absolute inset-x-0 bottom-3 mx-auto w-fit rounded-md shadow-lg"
          >
            <Button type="button" size="small" onClick={() => setFollow(true)}>
              <Icon name="download" />
              Jump to latest
            </Button>
          </Appear>
        </div>
        <span className="text-xs text-ink-muted">
          {foot({ shown: shown.length, total: counts.all }, mode)}
        </span>
      </div>
    </div>
  );
};

// One row as the stream draws it, with the divider above the first live
// line. Memoized: a draw renders only the rows that changed.
const StreamRow = memo(
  ({
    index,
    measure,
    row,
    first,
    query,
    multi,
    open,
    onToggle
  }: {
    // Its place in the lines shown, for the list to measure it by.
    index: number;
    measure: (el: HTMLElement | null) => void;
    row: Row;
    // The first live row after the stored ones.
    first: boolean;
    query: string;
    multi: boolean;
    open: boolean;
    onToggle: (id: string) => void;
  }) => {
    return (
      <div ref={measure} data-index={index}>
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
