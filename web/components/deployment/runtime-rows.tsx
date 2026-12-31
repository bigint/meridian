import { useRef } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { MAX_ROWS } from "@/lib/logs/tail";
import { formatNumber } from "@/lib/text";
import { clockSeconds } from "@/lib/time";
import { RuntimeTable } from "./runtime-table";
import type { Line, useRuntimeLines } from "./use-runtime-lines";

export const RuntimeRows = ({
  shown,
  long,
  pending,
  live,
  tail
}: {
  shown: readonly Line[];
  long: boolean;
  pending: boolean;
  live: boolean;
  tail: ReturnType<typeof useRuntimeLines>["tail"];
}) => {
  const scroller = useRef<HTMLDivElement>(null);
  const gap = tail.gaps.at(-1);
  const scrolled = (el: HTMLDivElement) => {
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 48 && tail.more)
      void tail.loadOlder();
  };

  return (
    <>
      {gap && (
        <p className="border-t border-line px-4 py-2.5 text-xs text-warn">
          The connection dropped: lines from {clockSeconds(gap.from)} to{" "}
          {clockSeconds(gap.to)} UTC may be missing. Refresh reads the stored
          ones.
        </p>
      )}
      {tail.paused && tail.waiting > 0 && (
        <div className="flex justify-center border-t border-line p-2">
          <Button
            type="button"
            variant="plain"
            size="small"
            onClick={tail.resume}
          >
            <Icon name="upload" />
            Load newer ({formatNumber(tail.waiting)})
          </Button>
        </div>
      )}
      <div
        ref={scroller}
        className="max-h-[32rem] overflow-auto border-t border-line [overflow-anchor:none]"
        onScroll={(e) => scrolled(e.currentTarget)}
      >
        <RuntimeTable
          lines={shown}
          long={long}
          scroller={scroller}
          empty={
            pending
              ? "Reading the stored lines…"
              : live
                ? "No lines from this deployment yet. New lines show here as they come."
                : "No lines from this deployment."
          }
        />
        {tail.cut && (
          <p className="p-3 text-center text-xs text-ink-muted">
            The table holds the newest {formatNumber(MAX_ROWS)} rows. Open in
            explorer for the rest.
          </p>
        )}
        {tail.olderState === "loading" && (
          <p className="p-3 text-center text-xs text-ink-muted">
            Loading older rows…
          </p>
        )}
        {tail.olderState === "failed" && (
          <p className="p-3 text-center text-xs text-ink-muted">
            Meridian couldn&apos;t load older rows.{" "}
            <button
              type="button"
              className="text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
              onClick={() => void tail.loadOlder()}
            >
              Try again
            </button>
          </p>
        )}
      </div>
    </>
  );
};
