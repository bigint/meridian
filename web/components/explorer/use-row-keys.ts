import { useCallback, useEffect, useLayoutEffect, useRef } from "react";
import type { VirtualRows } from "@/components/ui/virtual";
import { selecting } from "@/lib/selecting";

export const useRowKeys = ({
  ids,
  onPick,
  onOpen,
  scroller,
  list
}: {
  ids: string[];
  onPick: (id: string | null) => void;
  onOpen: () => void;
  scroller: React.RefObject<HTMLElement | null>;
  list: VirtualRows;
}) => {
  // A row the keyboard moved to may not be drawn yet: scroll to it, focus once drawn.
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

  // Handlers read through a ref so they stay stable and rows redraw only on their own props.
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
      if (next === 0) scroller.current?.scrollTo({ top: 0 });
      else virtualizer.scrollToIndex(next);
    },
    [scroller]
  );
  const toggle = useCallback((id: string, on: boolean) => {
    if (!selecting()) latest.current.onPick(on ? null : id);
  }, []);
  return { keyDown, toggle };
};
