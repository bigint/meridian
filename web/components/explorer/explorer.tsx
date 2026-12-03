"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  useSyncExternalStore
} from "react";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Icon, type IconName } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { LivePill } from "@/components/ui/live-pill";
import { ApiError } from "@/lib/api/client";
import { type QueryResult, queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { Histogram } from "./histogram";
import { type FeedStatus, LiveFeed } from "./live-feed";
import {
  CHIPS,
  DEFAULT_RANGE,
  day,
  fromInput,
  fromParam,
  isRangeKey,
  moment,
  RANGES,
  type RangeKey,
  rangeOf,
  SUGGESTIONS,
  span,
  toInput,
  toParam
} from "./model";
import {
  charIndex,
  filterOf,
  isSource,
  type Source,
  shape,
  withTerm
} from "./mql";
import { ExplorerOff } from "./off";
import { QueryInput } from "./query-input";
import { ResultTable } from "./result-table";
import { DETAIL_ID, RowDetail } from "./row-detail";
import { type Run, useResults } from "./use-results";

type QueryError = components["schemas"]["QueryError"];

const CHIP_ICON: Record<Source, IconName> = {
  logs: "logs",
  build_logs: "build",
  http: "globe"
};

const TITLE: Record<Source, string> = {
  logs: "Runtime log lines",
  build_logs: "Build log lines",
  http: "HTTP requests"
};

// The URL keeps the view: ?q= the query, ?range= a preset (15 min when
// absent), or ?from= and ?to= a custom range.
const useView = () => {
  const params = useSearchParams();
  const q = params.get("q") ?? "";
  const from = fromParam(params.get("from"));
  const to = fromParam(params.get("to"));
  const asked = params.get("range");
  const custom = from !== null && to !== null && from < to;
  const range: RangeKey = custom
    ? "custom"
    : isRangeKey(asked) && asked !== "custom"
      ? asked
      : DEFAULT_RANGE;
  return { q, range, from: custom ? from : null, to: custom ? to : null };
};

const writeView = (
  next: { q?: string; range?: RangeKey; from?: number; to?: number },
  push: boolean
) => {
  const params = new URLSearchParams(window.location.search);
  if (next.q !== undefined) {
    if (next.q.trim() === "") params.delete("q");
    else params.set("q", next.q);
  }
  if (next.range !== undefined) {
    params.delete("from");
    params.delete("to");
    if (next.range === DEFAULT_RANGE) params.delete("range");
    else params.set("range", next.range);
    if (
      next.range === "custom" &&
      next.from !== undefined &&
      next.to !== undefined
    ) {
      params.set("from", toParam(next.from));
      params.set("to", toParam(next.to));
    }
  }
  const search = params.toString();
  const url = `${window.location.pathname}${search ? `?${search}` : ""}${window.location.hash}`;
  if (push) window.history.pushState(null, "", url);
  else window.history.replaceState(null, "", url);
};

// Whether the tab is hidden: live waits while it is.
const onVisibility = (changed: () => void) => {
  document.addEventListener("visibilitychange", changed);
  return () => document.removeEventListener("visibilitychange", changed);
};
const usePageHidden = () =>
  useSyncExternalStore(
    onVisibility,
    () => document.visibilityState === "hidden",
    () => false
  );

// The Run button's shortcut, as this keyboard has it.
const noChange = () => () => {};
const useMac = () =>
  useSyncExternalStore(
    noChange,
    () => /Mac|iPhone|iPad/.test(navigator.platform),
    () => true
  );

// The services a query can keep: its top service terms (=, !=) narrow the
// project's; with an or at the top, any.
const watchedOf = (
  query: string,
  services: { id: number; name: string }[]
): Set<number> => {
  const { terms, or } = filterOf(query);
  let kept = services;
  if (!or)
    for (const t of terms) {
      if (t.name !== "service") continue;
      const is = (s: { id: number; name: string }) =>
        s.name === t.value || String(s.id) === t.value;
      if (t.op === "=") kept = kept.filter(is);
      else if (t.op === "!=") kept = kept.filter((s) => !is(s));
    }
  return new Set(kept.map((s) => s.id));
};

const queryErrorOf = (error: unknown): QueryError | null => {
  if (!(error instanceof ApiError) || error.status !== 422) return null;
  const body = error.body as Partial<QueryError> | null;
  return body &&
    typeof body.code === "string" &&
    typeof body.message === "string"
    ? (body as QueryError)
    : null;
};

// The explorer: a query bar, the range, the sources and suggestions, then
// the result's histogram, rows and the picked row's detail. Live reads the
// rows newer than the newest shown whenever the agents stream a line.
export const Explorer = ({
  projectId,
  projectName,
  services
}: {
  projectId: number;
  projectName: string;
  services: { id: number; name: string }[];
}) => {
  const view = useView();
  const { q, range } = view;
  const viewKey = `${q}\n${range}\n${view.from}\n${view.to}`;

  // When the view last ran: a new view runs at once, and Run runs the same
  // view again. Null until the page is in the browser, so the server's
  // render and the first client one agree.
  const [ran, setRan] = useState<{ key: string; at: number } | null>(null);
  useEffect(() => {
    setRan((r) => (r?.key === viewKey ? r : { key: viewKey, at: Date.now() }));
  }, [viewKey]);
  const asked = ran?.key === viewKey ? ran.at : null;
  const at = asked === null ? null : Math.floor(asked / 1000);
  const preset = rangeOf(range);
  const run: Run | null =
    at === null || asked === null
      ? null
      : range === "custom" && view.from !== null && view.to !== null
        ? {
            query: q,
            from: view.from,
            to: view.to,
            relative: null,
            at: asked
          }
        : {
            query: q,
            from: at - preset.seconds,
            to: at,
            relative: preset.seconds,
            at: asked
          };

  const results = useResults(projectId, run);
  const { first, answer } = results;
  const off = historyCode(first.error) === "off";
  const problem = queryErrorOf(first.error);
  const observability = useQuery({ ...queries.observability(), enabled: off });

  // The field holds the draft; a new view in the URL starts it over.
  const [draft, setDraft] = useState(q);
  const [draftFor, setDraftFor] = useState(q);
  if (draftFor !== q) {
    setDraftFor(q);
    setDraft(q);
  }

  // A new query goes into the URL, as a step Back undoes; the same one runs
  // again.
  const runQuery = useCallback(
    (text: string) => {
      const next = text.trim() === "" ? "" : text;
      if (next !== q) writeView({ q: next }, true);
      else setRan({ key: viewKey, at: Date.now() });
    },
    [q, viewKey]
  );
  const setRange = (key: RangeKey) => {
    if (key === "custom") {
      const shown = answer ?? run;
      const to = shown?.to ?? Math.floor(Date.now() / 1000);
      const from = shown?.from ?? to - 900;
      writeView({ range: "custom", from, to }, false);
    } else writeView({ range: key }, false);
  };

  const shaped = shape(q);
  const source: Source =
    answer?.source ?? (isSource(shaped.source) ? shaped.source : "logs");
  const addTerm = (name: string, op: string, value: string) => {
    const next = withTerm(q, source, name, op, value);
    setDraft(next);
    runQuery(next);
  };

  // Picking a row; a new run picks its newest.
  const [pick, setPick] = useState<{ key: string; id: string } | null>(null);
  const picked =
    pick?.key === results.key
      ? pick.id
      : typeof results.current?.rows[0]?.id === "string"
        ? (results.current.rows[0].id as string)
        : null;
  const pickedRow = results.rows.find((r) => r.id === picked) ?? null;

  // Live: on while the range ends now, the result is in and the tab shows.
  const [live, setLive] = useState(true);
  const [feed, setFeed] = useState<FeedStatus>("connecting");
  const [feedFor, setFeedFor] = useState(source);
  if (feedFor !== source) {
    setFeedFor(source);
    setFeed("connecting");
  }
  const hidden = usePageHidden();
  const mac = useMac();
  const following = live && run?.relative != null;
  const liveOn = following && results.current !== undefined && !hidden;
  const scroller = useRef<HTMLElement>(null);
  const nudged = useRef<number | null>(null);
  const busy = useRef(false);
  // When the run's rows and its histogram were last read.
  const reads = useRef({ key: "", rows: 0, histogram: 0 });
  const { loadNewer, refreshHistogram } = results;
  const resultsKey = results.key;
  useEffect(() => {
    if (!liveOn) return;
    const t0 = Date.now();
    if (reads.current.key !== resultsKey) {
      // A new run: its first page was just read.
      reads.current = { key: resultsKey, rows: t0, histogram: t0 };
      nudged.current = null;
    }
    // Back from a hidden tab (or a pause): read at once.
    else nudged.current = t0 - 2_500;
    // Build logs have no stream: they are read every 5 s. Lines from a
    // stream wait 2.5 s for the agents to ship them to ClickHouse, then one
    // read covers them all; with no stream, the rows are read every 30 s.
    // The histogram is read again every minute, live counting the new rows
    // into it between.
    const every = source === "build_logs" ? 5_000 : 30_000;
    const timer = setInterval(async () => {
      if (busy.current) return;
      const t = Date.now();
      const r = reads.current;
      if (t - r.histogram >= 60_000) {
        busy.current = true;
        r.histogram = t;
        await refreshHistogram();
        busy.current = false;
        return;
      }
      const due =
        (nudged.current !== null && t - nudged.current >= 2_500) ||
        t - r.rows >= every;
      if (!due) return;
      busy.current = true;
      nudged.current = null;
      r.rows = t;
      await loadNewer((scroller.current?.scrollTop ?? 0) > 4);
      busy.current = false;
    }, 1_000);
    return () => clearInterval(timer);
  }, [liveOn, source, loadNewer, refreshHistogram, resultsKey]);

  // The run again from now: the newest rows, at the top.
  const rerun = () => {
    setRan({ key: viewKey, at: Date.now() });
    scroller.current?.scrollTo({ top: 0 });
  };

  const watched = watchedOf(q, services);
  const [linkCopied, setLinkCopied] = useState(false);
  const copyLink = async () => {
    try {
      await navigator.clipboard.writeText(window.location.href);
      setLinkCopied(true);
      setTimeout(() => setLinkCopied(false), 2000);
    } catch {
      setLinkCopied(false);
    }
  };

  if (off) {
    return (
      <ExplorerOff
        project={projectName}
        services={services}
        eventDays={observability.data?.event_days ?? null}
        metricsDays={observability.data?.metrics_days ?? null}
        query={q}
        range={
          range === "custom" && run
            ? span(run.from, run.to)
            : range === "1h"
              ? "last hour"
              : `last ${preset.label.replace("min", "minutes")}`
        }
      />
    );
  }

  const errorAt =
    problem?.pos != null && draft === q ? charIndex(q, problem.pos) : null;
  const total = answer
    ? answer.histogram.buckets.reduce(
        (sum, b) => sum + Object.values(b.counts).reduce((a, n) => a + n, 0),
        0
      )
    : null;
  const shortened = answer?.warnings.find((w) =>
    w.startsWith("W_RANGE_SHORTENED")
  );
  const errorIndex =
    problem?.pos != null
      ? [...q.slice(0, charIndex(q, problem.pos))].length
      : 0;
  const otherWarnings =
    answer?.warnings.filter((w) => !w.startsWith("W_RANGE_SHORTENED")) ?? [];
  const spanText = answer
    ? `${span(answer.from, answer.to)} UTC${shortened && run ? `, shortened from ${day(new Date(run.from * 1000))}` : ""}`
    : run
      ? `${span(run.from, run.to)} UTC`
      : "";
  const rangeLabel = range === "custom" ? "custom range" : preset.label;
  const more = !!results.older.cursor && !results.older.done;
  const unavailable = historyCode(first.error) === "unavailable";

  return (
    <div className="flex flex-col gap-4">
      <section className="flex flex-col gap-3" aria-label="Query">
        <div className="flex flex-col gap-2.5 rounded-tile border border-line bg-surface p-3">
          <div className="flex flex-wrap items-center gap-2">
            <QueryInput
              value={draft}
              onChange={setDraft}
              onRun={() => runQuery(draft)}
              errorAt={errorAt}
              describedBy={problem ? "query-error" : undefined}
            />
            <Button
              type="button"
              variant="primary"
              onClick={() => runQuery(draft)}
              aria-label="Run"
              aria-keyshortcuts={mac ? "Meta+Enter" : "Control+Enter"}
              className="h-10 px-3.5"
            >
              <Icon name="play" />
              Run
              <kbd className="ms-1 inline-flex h-4.5 items-center rounded-sm border border-accent-ink/35 px-1.25 text-2xs text-accent-ink">
                {mac ? "⌘↵" : "Ctrl ↵"}
              </kbd>
            </Button>
          </div>
          <div className="flex flex-wrap items-center gap-2.5">
            {/* biome-ignore lint/a11y/useSemanticElements: a row of toggle buttons, not a form's fieldset */}
            <div
              className="inline-flex gap-0.5 rounded-lg border border-line bg-canvas p-0.5"
              role="group"
              aria-label="Time range"
            >
              {RANGES.map((r) => (
                <button
                  key={r.key}
                  type="button"
                  aria-pressed={r.key === range}
                  onClick={() => setRange(r.key)}
                  className="inline-flex h-6.5 cursor-pointer items-center rounded-md border border-transparent bg-transparent px-2.5 text-control font-medium text-ink-muted hover:text-ink aria-pressed:border-line aria-pressed:bg-surface aria-pressed:text-ink aria-pressed:shadow-xs"
                >
                  {r.label}
                </button>
              ))}
            </div>
            {range === "custom" && view.from !== null && view.to !== null && (
              <CustomRange from={view.from} to={view.to} />
            )}
            <span className="text-xs text-ink-muted">{spanText}</span>
            <Button
              type="button"
              pressed={following}
              onClick={() => setLive((v) => !v)}
              disabled={range === "custom"}
              title={
                range === "custom"
                  ? "Live follows a range that ends now"
                  : undefined
              }
              className="ms-auto"
            >
              <Icon name={following ? "pause" : "play"} />
              Live
            </Button>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {/* biome-ignore lint/a11y/useSemanticElements: a row of toggle buttons, not a form's fieldset */}
          <div className="inline-flex gap-1.5" role="group" aria-label="Source">
            {CHIPS.map((c) => {
              const icon = CHIP_ICON[c.source];
              return (
                <button
                  key={c.source}
                  type="button"
                  aria-pressed={shaped.source === c.source}
                  onClick={() => {
                    setDraft(c.query);
                    runQuery(c.query);
                  }}
                  className="inline-flex h-7 cursor-pointer items-center gap-1.5 rounded-full border border-line bg-canvas px-2.5 text-control text-ink-muted hover:text-ink aria-pressed:border-accent/40 aria-pressed:bg-accent-soft aria-pressed:text-accent-strong"
                >
                  <Icon name={icon} size={14} />
                  {c.label}
                </button>
              );
            })}
          </div>
          <span aria-hidden="true" className="mx-1 h-5 w-px bg-line" />
          <span className="text-xs text-ink-muted">Try</span>
          {(isSource(shaped.source) ? SUGGESTIONS[shaped.source] : []).map(
            (s) => {
              const on = q.trim() === s.query;
              return (
                <button
                  key={s.query}
                  type="button"
                  aria-pressed={on}
                  onClick={() => {
                    setDraft(s.query);
                    runQuery(s.query);
                  }}
                  className="inline-flex h-7 cursor-pointer items-center rounded-md border border-transparent bg-transparent px-2.5 text-control font-medium text-ink-muted hover:bg-raised hover:text-ink aria-pressed:border-line-strong aria-pressed:text-ink"
                >
                  {s.label}
                </button>
              );
            }
          )}
        </div>
      </section>

      <section
        className="flex flex-col rounded-tile border border-line bg-canvas"
        aria-labelledby="result-h"
      >
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
          <span className="inline-flex items-baseline gap-2.5">
            <h2 id="result-h" className="text-sm font-semibold">
              {TITLE[source]}
            </h2>
            <span className="text-xs text-ink-muted">
              {unavailable
                ? "history unavailable"
                : problem
                  ? "no rows"
                  : total === null
                    ? ""
                    : `${total.toLocaleString("en-US")} ${total === 1 ? "row" : "rows"}`}
            </span>
            {(results.stale || first.isFetching) && answer && (
              <Icon
                name="spinner"
                size={14}
                className="self-center text-ink-faint motion-safe:animate-spin"
              />
            )}
          </span>
          <span className="inline-flex items-center gap-2">
            {following && (
              <LivePill
                tone={
                  feed === "connecting" && source !== "build_logs"
                    ? "quiet"
                    : "live"
                }
              >
                {source === "build_logs"
                  ? "Live · checking every 5 s"
                  : feed === "streaming"
                    ? "Live · streamed from the agents"
                    : feed === "none"
                      ? "Live · checking every 30 s"
                      : "Live · connecting to the agents"}
              </LivePill>
            )}
            <Button
              type="button"
              variant="plain"
              size="small"
              onClick={copyLink}
            >
              <Icon name="link" size={14} />
              <span aria-live="polite">
                {linkCopied ? "Link copied" : "Copy link"}
              </span>
            </Button>
          </span>
        </div>

        {problem ? (
          <div className="p-4">
            <div
              id="query-error"
              className="flex items-start gap-2.5 rounded-tile border border-bad-line bg-bad-soft px-3.5 py-3"
              role="alert"
            >
              <Icon name="bad" className="mt-0.5 shrink-0 text-bad" />
              <div className="flex min-w-0 flex-col gap-1.5">
                <span>
                  <span className="font-mono text-bad">{problem.code}</span>{" "}
                  {problem.message}
                </span>
                {problem.pos != null && (
                  <pre className="overflow-x-auto font-mono text-xs/5 text-ink">
                    {q}
                    {"\n"}
                    <span className="text-bad">{" ".repeat(errorIndex)}^</span>
                    <span className="ms-2 font-sans text-ink-muted">
                      character {errorIndex + 1}
                    </span>
                  </pre>
                )}
                {(problem.code === "E_UNKNOWN_SOURCE" ||
                  problem.code === "E_NOT_SUPPORTED_YET") && (
                  <span className="text-xs text-ink-muted">
                    Pick <b>Logs</b>, <b>Build logs</b> or <b>HTTP</b> above.
                  </span>
                )}
              </div>
            </div>
          </div>
        ) : !answer || first.error ? (
          // Loading, history unavailable, or another failure.
          <div className="flex flex-col gap-1.5 p-4">
            <HistoryState query={first}>{null}</HistoryState>
            {unavailable && (
              <p className="text-xs text-ink-muted">
                See{" "}
                <Link
                  href="/settings/observability"
                  className="text-accent hover:underline"
                >
                  Settings → Observability
                </Link>
                .
              </p>
            )}
          </div>
        ) : (
          <Result data={answer}>
            {(data) => (
              <>
                <Histogram
                  histogram={data.histogram}
                  source={data.source}
                  from={data.from}
                  to={data.to}
                  rangeLabel={rangeLabel}
                  onTerm={(group) =>
                    addTerm(
                      data.source === "http" ? "status" : "level",
                      "=",
                      group
                    )
                  }
                />
                <div
                  className={cx(
                    "flex flex-wrap items-stretch",
                    results.stale && "opacity-60"
                  )}
                >
                  <ResultTable
                    rows={results.rows}
                    source={data.source}
                    words={shaped.words}
                    picked={picked}
                    onPick={(id) => setPick({ key: results.key, id })}
                    onOpen={() => document.getElementById(DETAIL_ID)?.focus()}
                    scroller={scroller}
                    newer={{
                      state: results.newerState,
                      cut: results.cut,
                      load:
                        results.cut || results.overflow
                          ? rerun
                          : async () => {
                              await loadNewer(false);
                              scroller.current?.scrollTo({ top: 0 });
                            }
                    }}
                    pending={
                      following && !results.cut
                        ? {
                            count: results.pending,
                            overflow: results.overflow,
                            show: () => {
                              if (results.overflow) rerun();
                              else results.showPending();
                              scroller.current?.scrollTo({ top: 0 });
                            }
                          }
                        : null
                    }
                    older={{
                      more,
                      dropped: results.dropped,
                      state: results.olderState,
                      load: results.loadOlder
                    }}
                    oldest={
                      results.older.done
                        ? moment(results.older.oldest ?? data.from)
                        : null
                    }
                    empty={`No ${data.source === "http" ? "requests" : "lines"} match this query between ${span(data.from, data.to)} UTC.`}
                  />
                  <RowDetail
                    row={pickedRow}
                    source={data.source}
                    onTerm={addTerm}
                  />
                </div>
              </>
            )}
          </Result>
        )}

        {!problem && answer && (shortened || otherWarnings.length > 0) && (
          <div
            className="flex flex-col gap-1 border-t border-line px-4 py-2.5 text-xs"
            role="status"
          >
            {shortened && (
              <span className="flex items-center gap-2">
                <Icon name="warn" size={14} className="text-warn" />
                <span className="font-mono text-warn">W_RANGE_SHORTENED</span>
                <span>
                  {shortened.replace(/^W_RANGE_SHORTENED:\s*/, "")}, so this
                  reads from {day(new Date(answer.from * 1000))}.
                </span>
              </span>
            )}
            {otherWarnings.map((w) => (
              <span key={w} className="flex items-center gap-2">
                <Icon name="warn" size={14} className="text-warn" />
                <span>{w}</span>
              </span>
            ))}
          </div>
        )}
      </section>
      {following && !hidden && source !== "build_logs" && (
        <LiveFeed
          key={source}
          projectId={projectId}
          source={source}
          services={watched}
          onLines={() => {
            nudged.current ??= Date.now();
          }}
          onStatus={setFeed}
        />
      )}
    </div>
  );
};

// Hands the answer to its children, named for what it is.
const Result = ({
  data,
  children
}: {
  data: QueryResult;
  children: (data: QueryResult) => React.ReactNode;
}) => {
  return children(data);
};

// From and to for a custom range, in UTC. A complete, ordered pair moves
// the URL when a field is left or Enter is pressed; Back or another range
// puts the fields back.
const CustomRange = ({ from, to }: { from: number; to: number }) => {
  const shown = { from: toInput(from), to: toInput(to) };
  const [fields, setFields] = useState(shown);
  const [fieldsFor, setFieldsFor] = useState(shown);
  if (fieldsFor.from !== shown.from || fieldsFor.to !== shown.to) {
    setFieldsFor(shown);
    setFields(shown);
  }
  const commit = () => {
    const a = fromInput(fields.from);
    const b = fromInput(fields.to);
    if (a !== null && b !== null && a < b && (a !== from || b !== to))
      writeView({ range: "custom", from: a, to: b }, false);
  };
  const keyDown = (e: React.KeyboardEvent) => {
    if (e.key === "Enter") commit();
  };
  return (
    <div className="inline-flex items-center gap-1.5">
      <label htmlFor="obs-from" className="text-xs text-ink-muted">
        From
      </label>
      <input
        id="obs-from"
        type="datetime-local"
        value={fields.from}
        onChange={(e) => setFields({ ...fields, from: e.target.value })}
        onBlur={commit}
        onKeyDown={keyDown}
        className="h-8 w-48 text-control"
      />
      <label htmlFor="obs-to" className="text-xs text-ink-muted">
        to
      </label>
      <input
        id="obs-to"
        type="datetime-local"
        value={fields.to}
        onChange={(e) => setFields({ ...fields, to: e.target.value })}
        onBlur={commit}
        onKeyDown={keyDown}
        className="h-8 w-48 text-control"
      />
    </div>
  );
};
