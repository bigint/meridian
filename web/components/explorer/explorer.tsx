"use client";

import Link from "next/link";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { LivePill } from "@/components/ui/live-pill";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";
import { shortDate } from "@/lib/time";
import { useCopy } from "@/lib/use-copy";
import { Histogram } from "./histogram";
import { type FeedStatus, LiveFeed } from "./live-feed";
import { moment, type RangeKey, rangeOf, span } from "./model";
import {
  charIndex,
  filterOf,
  isSource,
  type Source,
  shape,
  withTerm
} from "./mql";
import { QueryBar } from "./query-bar";
import { QUERY_ERROR_ID, QueryErrorBox, queryErrorOf } from "./query-error";
import { ResultTable } from "./result-table";
import { DETAIL_ID, RowDetail } from "./row-detail";
import { SourceChips } from "./source-chips";
import { useLiveReads, usePageHidden } from "./use-live-reads";
import { type Run, useResults } from "./use-results";
import { useView, writeView } from "./use-view";

const TITLE: Record<Source, string> = {
  logs: "Runtime log lines",
  build_logs: "Build log lines",
  http: "HTTP requests"
};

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

// The explorer: a query bar, the range, the sources and suggestions, then
// the result's histogram, rows and the picked row's detail. Live reads the
// rows newer than the newest shown whenever the agents stream a line.
export const Explorer = ({
  projectId,
  services
}: {
  projectId: number;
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
  const problem = queryErrorOf(first.error);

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

  const shaped = useMemo(() => shape(q), [q]);
  const source: Source =
    answer?.source ?? (isSource(shaped.source) ? shaped.source : "logs");
  // Puts text in the field and runs it.
  const runText = (text: string) => {
    setDraft(text);
    runQuery(text);
  };
  const addTerm = (name: string, op: string, value: string) => {
    runText(withTerm(q, source, name, op, value));
  };

  // The row whose line was clicked; a new run picks none.
  const [pick, setPick] = useState<{ key: string; id: string } | null>(null);
  const picked = pick?.key === results.key ? pick.id : null;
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
  const following = live && run?.relative != null;
  const scroller = useRef<HTMLElement>(null);
  const nudge = useLiveReads({
    on: following && results.current !== undefined && !hidden,
    source,
    resultsKey: results.key,
    loadNewer: results.loadNewer,
    refreshHistogram: results.refreshHistogram,
    scroller
  });
  const { loadNewer } = results;

  // The run again from now: the newest rows, at the top.
  const rerun = () => {
    setRan({ key: viewKey, at: Date.now() });
    scroller.current?.scrollTo({ top: 0 });
  };

  const watched = watchedOf(q, services);
  const { copied: linkCopied, copy } = useCopy(2000);

  const errorAt =
    problem?.pos != null && draft === q ? charIndex(q, problem.pos) : null;
  const total = answer
    ? answer.histogram.buckets.reduce(
        (sum, b) => sum + Object.values(b.counts).reduce((a, n) => a + n, 0),
        0
      )
    : null;
  const shortened = answer?.warnings.find(
    (w) => w.code === "W_RANGE_SHORTENED"
  );
  const otherWarnings =
    answer?.warnings.filter((w) => w.code !== "W_RANGE_SHORTENED") ?? [];
  const spanText = answer
    ? `${span(answer.from, answer.to)} UTC${shortened && run ? `, shortened from ${shortDate(run.from * 1000)}` : ""}`
    : run
      ? `${span(run.from, run.to)} UTC`
      : "";
  const rangeLabel = range === "custom" ? "custom range" : preset.label;
  const more = !!results.older.cursor && !results.older.done;
  const unavailable = historyCode(first.error) === "unavailable";

  return (
    <div className="flex flex-col gap-4">
      <section className="flex flex-col gap-3" aria-label="Query">
        <QueryBar
          draft={draft}
          onDraft={setDraft}
          onRun={() => runQuery(draft)}
          errorAt={errorAt}
          describedBy={problem ? QUERY_ERROR_ID : undefined}
          range={range}
          onRange={setRange}
          custom={
            range === "custom" && view.from !== null && view.to !== null
              ? { from: view.from, to: view.to }
              : null
          }
          spanText={spanText}
          following={following}
          onLive={() => setLive((v) => !v)}
        />
        <SourceChips query={q} source={shaped.source} onQuery={runText} />
      </section>

      <section
        className="flex flex-col rounded-card border border-line bg-canvas"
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
                    : pluralize(total, "row")}
            </span>
            {(results.stale || first.isFetching) && answer && (
              <Icon
                name="spinner"
                size={14}
                className="self-center text-ink-subtle motion-safe:animate-spin"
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
              onClick={() => copy(window.location.href)}
            >
              <Icon name="link" size={14} />
              {linkCopied ? "Link copied" : "Copy link"}
            </Button>
            <span role="status" className="sr-only">
              {linkCopied ? "Link copied" : ""}
            </span>
          </span>
        </div>

        {problem ? (
          <QueryErrorBox query={q} problem={problem} />
        ) : !answer || first.error ? (
          // Loading, history unavailable, or another failure.
          <div className="flex flex-col gap-1.5 p-4">
            <HistoryState query={first}>{null}</HistoryState>
            {unavailable && (
              <p className="text-xs text-ink-muted">
                See{" "}
                <Link
                  href="/settings/database"
                  className="text-accent hover:underline"
                >
                  Settings → Database
                </Link>
                .
              </p>
            )}
          </div>
        ) : (
          <>
            <Histogram
              histogram={answer.histogram}
              source={answer.source}
              from={answer.from}
              to={answer.to}
              rangeLabel={rangeLabel}
              onTerm={(group) =>
                addTerm(
                  answer.source === "http" ? "status" : "level",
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
                source={answer.source}
                words={shaped.words}
                picked={picked}
                onPick={(id) =>
                  setPick(id === null ? null : { key: results.key, id })
                }
                // The detail draws once the pick is in.
                onOpen={() =>
                  requestAnimationFrame(() =>
                    document.getElementById(DETAIL_ID)?.focus()
                  )
                }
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
                    ? moment(results.older.oldest ?? answer.from)
                    : null
                }
                empty={`No ${answer.source === "http" ? "requests" : "lines"} match this query between ${span(answer.from, answer.to)} UTC.`}
              />
              <RowDetail
                row={pickedRow}
                source={answer.source}
                onTerm={addTerm}
                onClose={() => {
                  // Back to the line that opened it.
                  if (picked)
                    scroller.current
                      ?.querySelector<HTMLButtonElement>(
                        `[data-row="${CSS.escape(picked)}"]`
                      )
                      ?.focus();
                  setPick(null);
                }}
              />
            </div>
          </>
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
                  {shortened.message}, so this reads from{" "}
                  {shortDate(answer.from * 1000)}.
                </span>
              </span>
            )}
            {otherWarnings.map((w) => (
              <span key={w.message} className="flex items-center gap-2">
                <Icon name="warn" size={14} className="text-warn" />
                <span>{w.message}</span>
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
          onLines={nudge}
          onStatus={setFeed}
        />
      )}
    </div>
  );
};
