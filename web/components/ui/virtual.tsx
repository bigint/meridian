"use client";

import { useVirtualizer } from "@tanstack/react-virtual";
import { useCallback, useLayoutEffect, useRef, useState } from "react";

const OVERSCAN = 12; // rows drawn past each edge of the view

// A long list drawn only where it can be seen: the rows in view and a few
// either side, the space of the rest held open above and below them. Each
// row is measured once it draws, so rows of any height (wrapped lines,
// opened details) scroll true.
//
// newest says which end new rows come in at. "end" is a log read oldest
// first: rows added above (older pages) keep the rows on screen where they
// were, and following holds the view at the end as rows come. "start" is a
// list newest first: at the very top new rows show; scrolled down, the rows
// on screen stay where they were as rows come in above them.
//
// Every row's element takes the hook's measure as its ref and its item's
// index as data-index. The element marking where the list starts (Rows
// draws one; a table draws its top SpacerRow) takes start as its ref:
// whatever sits above the list in the scroller (a header, a bar) is
// measured through it.
export const useVirtualRows = <T,>({
  rows,
  keyOf,
  scroller,
  estimate,
  newest,
  follow = false,
  header = 0
}: {
  rows: readonly T[];
  keyOf: (row: T, index: number) => string | number;
  scroller: React.RefObject<HTMLElement | null>;
  // A row's height (px) before it is measured.
  estimate: number;
  newest: "start" | "end";
  // newest "end" only: the view stays at the end as rows come.
  follow?: boolean;
  // px a sticky header covers at the scroller's top: a row scrolled to
  // stops below it.
  header?: number;
}) => {
  // The key function changes only with the rows, so the measurements are
  // worked out again only when the rows change, not on every scroll.
  const keys = useRef(keyOf);
  keys.current = keyOf;
  const getItemKey = useCallback(
    (index: number) => {
      const row = rows[index];
      return row === undefined ? index : keys.current(row, index);
    },
    [rows]
  );

  // How far below the scroller's top the list starts.
  const [margin, setMargin] = useState(0);
  const marker = useRef<HTMLElement | null>(null);
  const start = useCallback((el: HTMLElement | null) => {
    marker.current = el;
  }, []);

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroller.current,
    estimateSize: () => estimate,
    getItemKey,
    overscan: OVERSCAN,
    scrollMargin: margin,
    scrollPaddingStart: header,
    // Rows coming in at the start of a newest-first list hold the view only
    // once it has left the top, as the browser's own scroll anchoring does.
    anchorTo:
      newest === "end" || (scroller.current?.scrollTop ?? 0) > 0
        ? "end"
        : "start",
    followOnAppend: newest === "end" && follow
  });

  useLayoutEffect(() => {
    const el = marker.current;
    const box = scroller.current;
    if (!el || !box) return;
    const at =
      el.getBoundingClientRect().top -
      box.getBoundingClientRect().top +
      box.scrollTop;
    if (Math.abs(at - margin) > 0.5) setMargin(at);
  });

  // Following, the view goes to the end whenever the rows change (or the
  // reader turns following on), not only when it was there already.
  const following = newest === "end" && follow;
  useLayoutEffect(() => {
    if (following && rows.length) virtualizer.scrollToEnd();
  }, [following, rows, virtualizer]);

  const items = virtualizer.getVirtualItems();
  const total = virtualizer.getTotalSize();
  const first = items[0];
  const last = items.at(-1);
  // Space held for the rows above and below the ones drawn. Above can go
  // below zero while the virtualizer holds a correction back (the rows are
  // drawn shifted); Rows draws that as a pull up.
  const before = first ? first.start - margin : 0;
  const after = last ? Math.max(0, total - (last.end - margin)) : 0;

  return {
    virtualizer,
    items,
    before,
    after,
    start,
    measure: virtualizer.measureElement
  };
};

export type VirtualRows = ReturnType<typeof useVirtualRows>;

// Sizes measured before no longer hold (the lines wrap now, or don't): every
// row is measured again as it draws, and the view stays at the row that was
// at its top (or at the end, when it was there).
export const useRemeasure = (list: VirtualRows, ...on: unknown[]) => {
  const { virtualizer } = list;
  const mounted = useRef(false);
  useLayoutEffect(() => {
    if (!mounted.current) {
      mounted.current = true;
      return;
    }
    const atEnd = virtualizer.isAtEnd(4);
    const top = virtualizer.getVirtualItemForOffset(
      virtualizer.scrollOffset ?? 0
    );
    virtualizer.measure();
    if (atEnd) virtualizer.scrollToEnd();
    else if (top) virtualizer.scrollToIndex(top.index, { align: "start" });
  }, [virtualizer, ...on]);
};

// The rows of a list that isn't a table, between the space held for the
// rest. className is the box around the rows (its width, its type).
export const Rows = ({
  list,
  className,
  children
}: {
  list: VirtualRows;
  className?: string;
  children: React.ReactNode;
}) => {
  return (
    <>
      <div ref={list.start} aria-hidden="true" />
      <div
        className={className}
        style={{
          paddingTop: Math.max(list.before, 0),
          marginTop: Math.min(list.before, 0),
          paddingBottom: list.after
        }}
      >
        {children}
      </div>
    </>
  );
};

// The space held in a table for the rows not drawn: one above the rows
// drawn (with the list's start as its ref) and one below.
export const SpacerRow = ({
  height,
  columns,
  ref
}: {
  height: number;
  columns: number;
  ref?: React.Ref<HTMLTableRowElement>;
}) => {
  return (
    <tr ref={ref}>
      <td
        aria-hidden="true"
        colSpan={columns}
        style={{
          height: Math.max(height, 0),
          padding: 0,
          border: 0
        }}
      />
    </tr>
  );
};
