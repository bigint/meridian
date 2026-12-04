"use client";

import { Button } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { CLASSES, type Class } from "./requests";

// Above the requests: the status classes with their counts, the host or
// path filter, and Pause or Resume.
export const RequestsToolbar = ({
  only,
  onOnly,
  total,
  counts,
  query,
  onQuery,
  paused,
  canPause,
  onPause,
  onResume
}: {
  only: Class;
  onOnly: (only: Class) => void;
  // The rows shown before the filters, and how many of each class.
  total: number;
  counts: ReadonlyMap<Class, number>;
  query: string;
  onQuery: (query: string) => void;
  paused: boolean;
  canPause: boolean;
  onPause: () => void;
  onResume: () => void;
}) => {
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Segmented role="group" aria-label="Filter by status">
        {CLASSES.map((c) => (
          <button
            key={c}
            type="button"
            aria-pressed={only === c}
            onClick={() => onOnly(c)}
            className={segmentClass()}
          >
            {c === "all" ? "All" : c}{" "}
            <b>{c === "all" ? total : (counts.get(c) ?? 0)}</b>
          </button>
        ))}
      </Segmented>
      <label htmlFor="requests-q" className="ms-auto text-xs text-ink-muted">
        Host or path
      </label>
      <input
        id="requests-q"
        type="search"
        autoComplete="off"
        className="w-60 font-mono"
        placeholder="example.com/api"
        value={query}
        onChange={(e) => onQuery(e.target.value)}
      />
      <Button
        type="button"
        size="small"
        disabled={!canPause}
        onClick={paused ? onResume : onPause}
      >
        {paused ? "Resume" : "Pause"}
      </Button>
    </div>
  );
};
