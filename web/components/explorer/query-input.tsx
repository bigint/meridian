"use client";

import { useRef } from "react";
import { Icon } from "@/components/icon";
import { cx } from "@/lib/cx";
import { type Paint, paint } from "./mql";

export const PAINT: Record<Paint, string> = {
  source: "font-semibold text-chart-1",
  punct: "text-ink-faint",
  op: "text-ink-muted",
  field: "text-chart-2",
  value: "text-chart-3",
  plain: "text-ink"
};

// The query field: a plain input whose text is transparent, over a copy of
// it drawn in colour. A character the server reported an error at is
// underlined. Cmd/Ctrl+Enter (or Enter) runs it.
export const QueryInput = ({
  value,
  onChange,
  onRun,
  errorAt,
  describedBy
}: {
  value: string;
  onChange: (value: string) => void;
  onRun: () => void;
  // The index the error is about, when the field still holds that query.
  errorAt: number | null;
  describedBy?: string;
}) => {
  const mirror = useRef<HTMLDivElement>(null);
  const sync = (input: HTMLInputElement) => {
    if (mirror.current) mirror.current.scrollLeft = input.scrollLeft;
  };
  const pieces = paint(value);
  // The character the error is at, whole (an emoji is two code units): the
  // last one when the error is past the end.
  const at =
    errorAt === null || value === ""
      ? null
      : errorAt < value.length
        ? errorAt
        : value.length - ([...value].at(-1)?.length ?? 1);
  return (
    <div className="relative h-10 min-w-0 flex-[1_1_420px] rounded-lg border border-line-strong bg-canvas focus-within:border-accent">
      <label htmlFor="mql" className="sr-only">
        MQL query
      </label>
      <Icon
        name="terminal"
        className="pointer-events-none absolute top-3 left-3 text-ink-faint"
      />
      <div
        ref={mirror}
        aria-hidden="true"
        className="pointer-events-none absolute inset-y-0 right-3 left-8.5 flex items-center overflow-hidden font-mono text-control whitespace-pre"
      >
        <span>
          {pieces.map((p) => {
            if (at === null || at < p.start || at >= p.end)
              return (
                <span key={p.start} className={PAINT[p.paint]}>
                  {p.text}
                </span>
              );
            const i = at - p.start;
            const width = String.fromCodePoint(
              p.text.codePointAt(i) ?? 32
            ).length;
            return (
              <span key={p.start} className={PAINT[p.paint]}>
                {p.text.slice(0, i)}
                <span className="underline decoration-bad decoration-wavy underline-offset-4">
                  {p.text.slice(i, i + width)}
                </span>
                {p.text.slice(i + width)}
              </span>
            );
          })}
          {/* Room past the last character, so the caret's end scrolls like the input's. */}
          <span className="inline-block w-3" />
        </span>
      </div>
      <input
        id="mql"
        type="text"
        spellCheck={false}
        autoComplete="off"
        autoCapitalize="off"
        value={value}
        placeholder="Write a query, or type anything to search your logs"
        aria-describedby={describedBy}
        aria-invalid={errorAt !== null || undefined}
        onChange={(e) => {
          onChange(e.target.value);
          sync(e.target);
        }}
        onScroll={(e) => sync(e.currentTarget)}
        onSelect={(e) => sync(e.currentTarget)}
        onKeyDown={(e) => {
          // Enter while an input method is composing picks a character.
          if (
            e.key === "Enter" &&
            !e.nativeEvent.isComposing &&
            e.keyCode !== 229
          ) {
            e.preventDefault();
            onRun();
          }
        }}
        className={cx(
          "relative block h-full w-full max-w-none rounded-lg border-0 bg-transparent py-0 pr-3 pl-8.5 font-mono text-control text-transparent caret-ink outline-none selection:bg-accent-soft selection:text-transparent placeholder:font-sans placeholder:text-ink-faint focus:border-0 focus:outline-none"
        )}
      />
    </div>
  );
};
