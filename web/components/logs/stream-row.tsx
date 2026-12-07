import { memo } from "react";
import { clockSeconds } from "@/lib/time";
import { LogLine } from "./log-line";
import type { Row } from "./model";

export const StreamRow = memo(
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
    index: number;
    measure: (el: HTMLElement | null) => void;
    row: Row;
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
