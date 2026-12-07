import { useRef } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { MAX_ROWS } from "@/lib/logs/tail";
import { formatNumber } from "@/lib/text";
import { RuntimeTable } from "./runtime-table";
import type { Line, useRuntimeLines } from "./use-runtime-lines";

export const RuntimeRows = ({
  shown,
  long,
  service,
  pending,
  live,
  tail,
  following
}: {
  shown: readonly Line[];
  long: boolean;
  service: { id: string; name: string };
  pending: boolean;
  live: boolean;
  tail: ReturnType<typeof useRuntimeLines>["tail"];
  following: boolean;
}) => {
  const scroller = useRef<HTMLDivElement>(null);
  const scrolled = (el: HTMLDivElement) => {
    if (el.scrollHeight - el.scrollTop - el.clientHeight < 48 && tail.more)
      void tail.loadOlder();
  };

  return (
    <>
      {!following && tail.waiting > 0 && (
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
          service={service}
          scroller={scroller}
          empty={
            pending
              ? "Reading the stored lines…"
              : live
                ? "No lines in this range yet. New lines show here as they come."
                : "No lines in this range."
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
