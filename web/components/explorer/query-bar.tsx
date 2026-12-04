"use client";

import { useState } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { useMac } from "@/lib/use-mac";
import { fromInput, RANGES, type RangeKey, toInput } from "./model";
import { QueryInput } from "./query-input";
import { writeView } from "./use-view";

// The query bar: the MQL field and Run, then the range, the span it reads,
// and Live.
export const QueryBar = ({
  draft,
  onDraft,
  onRun,
  errorAt,
  describedBy,
  range,
  onRange,
  custom,
  spanText,
  following,
  onLive
}: {
  draft: string;
  onDraft: (text: string) => void;
  onRun: () => void;
  errorAt: number | null;
  describedBy: string | undefined;
  range: RangeKey;
  onRange: (key: RangeKey) => void;
  // The custom range's ends, when it is one.
  custom: { from: number; to: number } | null;
  spanText: string;
  following: boolean;
  onLive: () => void;
}) => {
  const mac = useMac();
  return (
    <div className="flex flex-col gap-2.5 rounded-card border border-line bg-surface p-3">
      <div className="flex flex-wrap items-center gap-2">
        <QueryInput
          value={draft}
          onChange={onDraft}
          onRun={onRun}
          errorAt={errorAt}
          describedBy={describedBy}
        />
        <Button
          type="button"
          variant="primary"
          onClick={onRun}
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
        <Segmented role="group" aria-label="Time range">
          {RANGES.map((r) => (
            <button
              key={r.key}
              type="button"
              aria-pressed={r.key === range}
              onClick={() => onRange(r.key)}
              className={segmentClass()}
            >
              {r.label}
            </button>
          ))}
        </Segmented>
        {custom && <CustomRange from={custom.from} to={custom.to} />}
        <span className="text-xs text-ink-muted">{spanText}</span>
        <Button
          type="button"
          pressed={following}
          onClick={onLive}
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
  );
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
