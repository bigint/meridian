import type { Dispatch, SetStateAction } from "react";
import type { QueryResult } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import type { Filters, Level, Status } from "./filters";
import { Histogram } from "./histogram";
import { moment, type Row, span } from "./model";
import { ResultTable } from "./result-table";
import { DETAIL_ID, RowDetail } from "./row-detail";
import type { useResults } from "./use-results";

export const ResultRows = ({
  answer,
  results,
  search,
  rangeLabel,
  narrow,
  picked,
  pickedRow,
  setPick,
  scroller,
  rerun
}: {
  answer: QueryResult;
  results: ReturnType<typeof useResults>;
  search: string | undefined;
  rangeLabel: string;
  narrow: (patch: Partial<Filters>) => void;
  picked: string | null;
  pickedRow: Row | null;
  setPick: Dispatch<SetStateAction<{ key: string; id: string } | null>>;
  scroller: React.RefObject<HTMLElement | null>;
  rerun: () => void;
}) => (
  <>
    <Histogram
      histogram={answer.histogram}
      source={answer.source}
      from={answer.from}
      to={answer.to}
      rangeLabel={rangeLabel}
      onTerm={(group) =>
        narrow(
          answer.source === "http"
            ? { status: [group as Status] }
            : { levels: [group as Level] }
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
        words={search ? [search] : []}
        picked={picked}
        onPick={(id) => setPick(id === null ? null : { key: results.key, id })}
        onOpen={() =>
          requestAnimationFrame(() =>
            document.getElementById(DETAIL_ID)?.focus()
          )
        }
        scroller={scroller}
        onNewer={rerun}
        older={{
          more: results.more,
          state: results.olderState,
          load: results.loadOlder
        }}
        oldest={
          results.current && !results.more
            ? moment(results.oldest ?? answer.from)
            : null
        }
        empty={`No ${answer.source === "http" ? "requests" : "lines"} match these filters between ${span(answer.from, answer.to)} UTC.`}
      />
      <RowDetail
        row={pickedRow}
        source={answer.source}
        onFilter={narrow}
        onClose={() => {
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
);
