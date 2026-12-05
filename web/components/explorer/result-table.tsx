"use client";

import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef
} from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import { Appear } from "@/components/ui/reveal";
import { SpacerRow, useVirtualRows } from "@/components/ui/virtual";
import { cx } from "@/lib/cx";
import { selecting } from "@/lib/selecting";
import { formatNumber, pluralize } from "@/lib/text";
import { shortId } from "@/lib/uuid";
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

// The line with every search word marked.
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

// Rows with their keys: identical rows share an id, so repeats count up.
const keyed = (rows: Row[]): [string, Row][] => {
  const seen = new Map<string, number>();
  return rows.map((row) => {
    const id = String(row.id);
    const n = seen.get(id) ?? 0;
    seen.set(id, n + 1);
    return [`${id}:${n}`, row];
  });
};

const ROW = 33; // px a row takes before it is measured
const HEADER = 34; // px the sticky header row takes

const short = (s: string, n: number) =>
  s.length > n ? `${s.slice(0, n)}…` : s;

// The rows, newest first: Load newer at the top, the next older page read
// as the end scrolls into view, and Oldest in range once the start is
// reached. Only a row's line picks it, so the rest of the row reads and
// selects as text, and the picked line closes its detail again. The picked
// row's line is the table's one stop for Tab; up and down (Home, End) move
// the pick, and Enter opens its detail. Only the rows in view are drawn.
export const ResultTable = ({
  rows,
  source,
  words,
  picked,
  onPick,
  onOpen,
  scroller,
  newer,
  pending,
  older,
  oldest,
  empty
}: {
  rows: Row[];
  source: Source;
  words: string[];
  picked: string | null;
  // null closes the detail.
  onPick: (id: string | null) => void;
  onOpen: () => void;
  scroller: React.RefObject<HTMLElement | null>;
  // cut: the newest rows were let go, and load reads them again.
  newer: {
    state: "idle" | "loading" | "failed";
    cut: boolean;
    load: () => void;
  };
  // overflow: more came than are held, and show runs the read again.
  pending: { count: number; overflow: boolean; show: () => void } | null;
  // dropped: older rows let go at the end, read again with load.
  older: {
    more: boolean;
    dropped: number;
    state: "idle" | "loading" | "failed";
    load: () => void;
  };
  oldest: string | null;
  empty: string;
}) => {
  const end = useRef<HTMLTableRowElement>(null);
  const { more, dropped, state, load } = older;

  // The next older page, as the end of the table comes into view; once
  // rows were let go there, only when asked.
  useEffect(() => {
    const target = end.current;
    const root = scroller.current;
    if (!target || !root || !more || dropped > 0 || state !== "idle") return;
    const watch = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) load();
      },
      { root, rootMargin: "200px" }
    );
    watch.observe(target);
    return () => watch.disconnect();
  }, [scroller, more, dropped, state, load]);

  const ids = useMemo(() => rows.map((r) => String(r.id)), [rows]);
  const stop = picked !== null && ids.includes(picked) ? picked : ids[0];
  const entries = useMemo(() => keyed(rows), [rows]);
  const list = useVirtualRows({
    rows: entries,
    keyOf: ([key]) => key,
    scroller,
    estimate: ROW,
    newest: "start",
    header: HEADER
  });

  // A row the keyboard moved to may be out of view, so not drawn: the list
  // scrolls to it, and it takes focus once it draws.
  const focusing = useRef<string | null>(null);
  useLayoutEffect(() => {
    const id = focusing.current;
    if (id === null) return;
    const el = scroller.current?.querySelector<HTMLButtonElement>(
      `[data-row="${CSS.escape(id)}"]`
    );
    if (!el) return;
    focusing.current = null;
    el.focus();
  });

  // The rows' handlers read the latest rows and callbacks through a ref, so
  // they stay the same from render to render and a row only draws again
  // when its own props change.
  const { virtualizer } = list;
  const latest = useRef({ ids, onPick, onOpen, virtualizer });
  useEffect(() => {
    latest.current = { ids, onPick, onOpen, virtualizer };
  });

  const keyDown = useCallback(
    (e: React.KeyboardEvent, id: string) => {
      const { ids, onPick, onOpen, virtualizer } = latest.current;
      if (e.key === "Enter") {
        e.preventDefault();
        onPick(id);
        onOpen();
        return;
      }
      const at = ids.indexOf(id);
      const next =
        e.key === "ArrowDown"
          ? Math.min(at + 1, ids.length - 1)
          : e.key === "ArrowUp"
            ? Math.max(at - 1, 0)
            : e.key === "Home"
              ? 0
              : e.key === "End"
                ? ids.length - 1
                : null;
      if (next === null) return;
      e.preventDefault();
      const to = ids[next];
      if (to === undefined) return;
      onPick(to);
      focusing.current = to;
      // The first row goes back to the very top, Load newer above it.
      if (next === 0) scroller.current?.scrollTo({ top: 0 });
      else virtualizer.scrollToIndex(next);
    },
    [scroller]
  );
  const toggle = useCallback((id: string, on: boolean) => {
    if (!selecting()) latest.current.onPick(on ? null : id);
  }, []);

  const build = source === "build_logs";
  return (
    <div className="relative min-w-0 flex-[2_1_560px]">
      {/* On its way out it keeps the count it last showed. */}
      <Appear
        show={Boolean(pending && pending.count > 0)}
        className="absolute top-21 left-1/2 z-20 -translate-x-1/2"
      >
        {pending && (
          <Button
            type="button"
            size="small"
            onClick={pending.show}
            className="shadow-lg"
          >
            <Icon name="upload" size={14} />
            {formatNumber(pending.count)}
            {pending.overflow ? "+" : ""} new{" "}
            {pending.count === 1 && !pending.overflow ? "row" : "rows"}
          </Button>
        )}
      </Appear>
      <section
        ref={scroller}
        className="max-h-240 overflow-auto [overflow-anchor:none]"
        aria-label="Result rows"
      >
        <table className="w-full table-fixed border-collapse text-sm">
          <thead>
            <tr className="cells:sticky cells:top-0 cells:z-10 cells:border-b cells:border-line cells:bg-surface cells:px-3 cells:py-2 cells:text-start cells:text-xs cells:font-medium cells:text-ink-muted">
              <th scope="col" className="w-44 ps-4!">
                Timestamp (UTC)
              </th>
              <th scope="col" className="w-26">
                {build ? "Deployment" : "Service"}
              </th>
              <th scope="col" className="pe-4!">
                {source === "http" ? "Request" : "Message"}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <td
                colSpan={3}
                className="border-b border-line bg-surface px-4 py-2 text-center"
              >
                {newer.cut && (
                  <span className="me-2 text-xs text-ink-muted">
                    Newer rows not kept ·
                  </span>
                )}
                <Button
                  type="button"
                  variant="plain"
                  size="small"
                  onClick={newer.load}
                  disabled={newer.state === "loading"}
                >
                  {newer.state === "loading" ? (
                    <Icon
                      name="spinner"
                      size={14}
                      className="motion-safe:animate-spin"
                    />
                  ) : (
                    <Icon name="upload" size={14} />
                  )}
                  {newer.cut ? "Back to the newest rows" : "Load newer"}
                </Button>
                {newer.state === "failed" && (
                  <span className="ms-2 text-xs text-bad" role="alert">
                    Couldn&apos;t load newer rows.
                  </span>
                )}
              </td>
            </tr>
            <SpacerRow ref={list.start} height={list.before} columns={3} />
            {list.items.map((item) => {
              const entry = entries[item.index];
              if (!entry) return null;
              const [key, row] = entry;
              const id = String(row.id);
              const first = key.endsWith(":0");
              return (
                <ResultRow
                  key={key}
                  index={item.index}
                  measure={list.measure}
                  row={row}
                  source={source}
                  words={words}
                  first={first}
                  on={first && id === picked}
                  tabbable={first && id === stop}
                  onKeyDown={keyDown}
                  onToggle={toggle}
                />
              );
            })}
            <SpacerRow height={list.after} columns={3} />
            {rows.length === 0 && (
              <tr>
                <td colSpan={3}>
                  <div className="flex flex-col items-center gap-2 px-4 py-10 text-center text-ink-muted">
                    <Icon name="search" size={20} />
                    <span>{empty}</span>
                  </div>
                </td>
              </tr>
            )}
            {oldest && rows.length > 0 && (
              <tr>
                <td
                  colSpan={3}
                  className="bg-surface p-3 text-center text-xs text-ink-muted"
                >
                  Oldest in range {oldest}
                </td>
              </tr>
            )}
            {more && (
              <tr ref={end}>
                <td
                  colSpan={3}
                  className="bg-surface p-3 text-center text-xs text-ink-muted"
                >
                  {dropped > 0 && state === "idle" ? (
                    <span className="inline-flex items-center gap-2">
                      {pluralize(dropped, "older row")} not kept ·
                      <Button type="button" size="small" onClick={load}>
                        Load again
                      </Button>
                    </span>
                  ) : state === "failed" ? (
                    <span className="inline-flex items-center gap-2">
                      Couldn&apos;t load older rows.
                      <Button type="button" size="small" onClick={load}>
                        Try again
                      </Button>
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-2">
                      <Icon
                        name="spinner"
                        size={14}
                        className="motion-safe:animate-spin"
                      />
                      Loading older rows
                    </span>
                  )}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </section>
    </div>
  );
};

// One row. Memoised: a pick, a key press or a new page draws again only
// the rows whose props changed. first is the first of identical rows, the
// one the keyboard and the pick reach.
const ResultRow = memo(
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
    // Its place in the rows, for the table to measure it by.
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
    const build = source === "build_logs";
    const group = groupOf(row, source);
    const look = lookOf(group);
    const at = stamp(text(row, "ts"));
    const said = source === "http" ? text(row, "status") : group;
    const service = build
      ? `deployment ${shortId(text(row, "deployment"))} of ${text(row, "service")}`
      : text(row, "service");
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
            {build
              ? `#${shortId(text(row, "deployment"))}`
              : text(row, "service")}
          </span>
          {build && (
            <span className="ms-1.5 text-xs text-ink-muted">
              {text(row, "service")}
            </span>
          )}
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
