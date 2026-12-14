import { memo } from "react";
import { cx } from "@/lib/cx";
import type { Source } from "./filters";
import {
  groupOf,
  lineOf,
  lookOf,
  type Row,
  serviceTone,
  stamp,
  text
} from "./model";

const Marked = ({ line, words }: { line: string; words: string[] }) => {
  const wanted = words.map((w) => w.toLowerCase()).filter(Boolean);
  if (!wanted.length) return <>{line}</>;
  const lower = line.toLowerCase();
  const parts: { text: string; hit: boolean; at: number }[] = [];
  let i = 0;
  while (i < line.length) {
    let next = -1;
    let length = 0;
    for (const w of wanted) {
      const at = lower.indexOf(w, i);
      if (at >= 0 && (next < 0 || at < next)) {
        next = at;
        length = w.length;
      }
    }
    if (next < 0) {
      parts.push({ text: line.slice(i), hit: false, at: i });
      break;
    }
    if (next > i) parts.push({ text: line.slice(i, next), hit: false, at: i });
    parts.push({ text: line.slice(next, next + length), hit: true, at: next });
    i = next + length;
  }
  return (
    <>
      {parts.map((p) =>
        p.hit ? (
          <mark
            key={p.at}
            className="rounded-xs bg-accent-soft text-accent-strong"
          >
            {p.text}
          </mark>
        ) : (
          <span key={p.at}>{p.text}</span>
        )
      )}
    </>
  );
};

const short = (s: string, n: number) =>
  s.length > n ? `${s.slice(0, n)}…` : s;

export const ResultRow = memo(
  ({
    index,
    measure,
    row,
    source,
    words,
    first,
    on,
    tabbable,
    onKeyDown,
    onToggle
  }: {
    index: number;
    measure: (el: HTMLElement | null) => void;
    row: Row;
    source: Source;
    words: string[];
    first: boolean;
    on: boolean;
    tabbable: boolean;
    onKeyDown: (e: React.KeyboardEvent, id: string) => void;
    onToggle: (id: string, on: boolean) => void;
  }) => {
    const id = String(row.id);
    const group = groupOf(row, source);
    const look = lookOf(group);
    const at = stamp(text(row, "ts"));
    const said = source === "http" ? text(row, "status") : group;
    const service = text(row, "service");
    const line = lineOf(row, source);
    return (
      <tr
        ref={measure}
        data-index={index}
        className={cx(
          "cells:border-b cells:border-line cells:py-1.5",
          on ? "cells:bg-accent-soft" : "hover:cells:bg-raised/50"
        )}
      >
        <td
          className={cx(
            "ps-4 pe-3 font-mono text-xs whitespace-nowrap text-ink-muted",
            on && "shadow-[inset_2px_0_0_var(--color-accent)]"
          )}
        >
          {at.day} {at.clock}
        </td>
        <td className="overflow-hidden px-3 whitespace-nowrap">
          <span
            className={cx(
              "rounded-sm px-1.25 py-0.5 font-mono text-xs",
              serviceTone(row.service_id)
            )}
          >
            {service}
          </span>
        </td>
        <td className="overflow-hidden pe-4 ps-3">
          <div className="flex min-w-0 items-center gap-2">
            <span
              className={cx("size-2 shrink-0 rounded-full", look.dot)}
              aria-hidden="true"
            />
            <span className={cx("w-10 shrink-0 font-mono text-xs", look.word)}>
              {said}
            </span>
            <button
              type="button"
              data-row={first ? id : undefined}
              tabIndex={tabbable ? 0 : -1}
              aria-current={on || undefined}
              aria-label={`${at.day} ${at.clock}, ${said}, ${service}: ${short(line, 120)}`}
              onKeyDown={(e) => onKeyDown(e, id)}
              onClick={() => onToggle(id, on)}
              className={cx(
                "min-w-0 cursor-pointer truncate border-0 bg-transparent p-0 text-start font-mono text-xs hover:underline",
                look.text
              )}
            >
              <Marked line={line} words={words} />
            </button>
          </div>
        </td>
      </tr>
    );
  }
);
