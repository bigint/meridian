import { useState } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { fromInput, RANGES, type RangeKey, toInput } from "./model";
import { writeView } from "./use-view";

export const RangeRow = ({
  range,
  onRange,
  custom,
  spanText,
  following,
  onLive
}: {
  range: RangeKey;
  onRange: (key: RangeKey) => void;
  custom: { from: number; to: number } | null;
  spanText: string;
  following: boolean;
  onLive: () => void;
}) => (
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
        range === "custom" ? "Live follows a range that ends now" : undefined
      }
      className="ms-auto"
    >
      <Icon name={following ? "pause" : "play"} />
      Live
    </Button>
  </div>
);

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
