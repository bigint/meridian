import { useCallback, useState } from "react";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Link } from "@/components/link";
import type { QueryResult } from "@/lib/api/queries";
import { shortDate } from "@/lib/time";
import { FilterBar } from "./filter-bar";
import { type Filters, filtersKey, type Source } from "./filters";
import { type RangeKey, span } from "./model";
import { QueryErrorBox, queryErrorOf } from "./query-error";
import { ResultHead } from "./result-head";
import { ResultRows } from "./result-rows";
import { ResultWarnings } from "./result-warnings";
import { useLive } from "./use-live";
import { type Run, useResults } from "./use-results";
import { useRun } from "./use-run";
import { useView, writeView } from "./use-view";

const summarize = (answer: QueryResult | undefined, run: Run | null) => {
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
  return { total, shortened, otherWarnings, spanText };
};

const ResultMissing = ({
  first,
  unavailable
}: {
  first: ReturnType<typeof useResults>["first"];
  unavailable: boolean;
}) => (
  <div className="flex flex-col gap-1.5 p-4">
    <HistoryState query={first}>{null}</HistoryState>
    {unavailable && (
      <p className="text-xs text-ink-muted">
        See{" "}
        <Link
          href="/settings/database"
          className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
        >
          Settings → Database
        </Link>
        .
      </p>
    )}
  </div>
);

const TITLE: Record<Source, string> = {
  logs: "Runtime log lines",
  http: "HTTP requests"
};

export const Explorer = ({
  projectId,
  services
}: {
  projectId: string;
  services: { id: string; name: string }[];
}) => {
  const view = useView();
  const { filters, range } = view;
  const { fkey, viewKey, setRan, preset, run } = useRun(view);

  const results = useResults(projectId, run);
  const { first, answer } = results;
  const problem = queryErrorOf(first.error);

  const setFilters = useCallback(
    (next: Filters) => {
      if (filtersKey(next) !== fkey) writeView({ filters: next }, true);
      else setRan({ key: viewKey, at: Date.now() });
    },
    [fkey, viewKey, setRan]
  );
  const setRange = (key: RangeKey) => {
    if (key === "custom") {
      const shown = answer ?? run;
      const to = shown?.to ?? Math.floor(Date.now() / 1000);
      const from = shown?.from ?? to - 900;
      writeView({ range: "custom", from, to }, false);
    } else writeView({ range: key }, false);
  };

  const source = answer?.source ?? filters.source;
  const narrow = (patch: Partial<Filters>) =>
    setFilters({ ...filters, ...patch });

  const [pick, setPick] = useState<{ key: string; id: string } | null>(null);
  const picked = pick?.key === results.key ? pick.id : null;
  const pickedRow = results.rows.find((r) => r.id === picked) ?? null;

  const ready = results.current !== undefined;
  const { following, setLive, scroller } = useLive({
    relative: run?.relative,
    ready,
    viewKey,
    setRan
  });

  const rerun = () => {
    setRan({ key: viewKey, at: Date.now() });
    scroller.current?.scrollTo({ top: 0 });
  };

  const { total, shortened, otherWarnings, spanText } = summarize(answer, run);
  const rangeLabel = range === "custom" ? "custom range" : preset.label;
  const unavailable = historyCode(first.error) === "unavailable";

  return (
    <div className="flex flex-col gap-4">
      <section className="flex flex-col gap-3" aria-label="Filters">
        <FilterBar
          filters={filters}
          onFilters={setFilters}
          services={services}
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
      </section>

      <section
        className="flex flex-col rounded-card border border-line bg-canvas"
        aria-labelledby="result-h"
      >
        <ResultHead
          title={TITLE[source]}
          unavailable={unavailable}
          problem={problem !== null}
          total={total}
          spinning={(results.stale || first.isFetching) && !!answer}
          following={following}
        />

        {problem ? (
          <QueryErrorBox problem={problem} />
        ) : !answer || first.error ? (
          <ResultMissing first={first} unavailable={unavailable} />
        ) : (
          <ResultRows
            answer={answer}
            results={results}
            search={filters.search}
            rangeLabel={rangeLabel}
            narrow={narrow}
            picked={picked}
            pickedRow={pickedRow}
            setPick={setPick}
            scroller={scroller}
            rerun={rerun}
          />
        )}

        {!problem && answer && (shortened || otherWarnings.length > 0) && (
          <ResultWarnings
            shortened={shortened}
            others={otherWarnings}
            from={answer.from}
          />
        )}
      </section>
    </div>
  );
};
