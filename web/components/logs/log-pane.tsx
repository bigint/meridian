import { useCallback, useRef, useState } from "react";
import { Icon } from "@/components/icon";
import { Spinner } from "@/components/pending";
import { Button } from "@/components/ui/button";
import { Appear } from "@/components/ui/reveal";
import { Rows, useRemeasure, useVirtualRows } from "@/components/ui/virtual";
import { MAX_ROWS } from "@/lib/logs/tail";
import { formatNumber } from "@/lib/text";
import type { Row } from "./model";
import { OlderBar } from "./older-bar";
import { StreamRow } from "./stream-row";
import { type HistoryMode, PAGE, type useStoredTail } from "./use-stored-tail";

const NEAR_BOTTOM = 4;
const ROW = 20;
const NEAR_TOP = 48;

type Tail = ReturnType<typeof useStoredTail>["tail"];

const StoredBar = ({ tail, stored }: { tail: Tail; stored: number }) => {
  const { more, olderState, loadOlder } = tail;
  return (
    <OlderBar
      state={olderState}
      more={more}
      onLoad={() => void loadOlder()}
      note={
        more
          ? `Scrolling up loads older lines · the newest ${PAGE} stored lines come first`
          : tail.cut
            ? `The page holds the newest ${formatNumber(MAX_ROWS)} lines. Open in explorer for older ones.`
            : stored > 0
              ? "The oldest stored line for this query is above."
              : "No lines are stored for this query yet."
      }
    />
  );
};

export const LogPane = ({
  name,
  mode,
  tail,
  shown,
  stored,
  firstLive,
  deferredQuery,
  multi,
  wrap,
  follow,
  setFollow
}: {
  name: string;
  mode: HistoryMode;
  tail: Tail;
  shown: Row[];
  stored: number;
  firstLive: Row | undefined;
  deferredQuery: string;
  multi: boolean;
  wrap: boolean;
  follow: boolean;
  setFollow: (follow: boolean) => void;
}) => {
  const { rows, more, olderState, loadOlder } = tail;
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());
  const scroller = useRef<HTMLDivElement>(null);
  const list = useVirtualRows({
    rows: shown,
    keyOf: (row) => row.id,
    scroller,
    estimate: ROW,
    newest: "end",
    follow
  });
  // Wrapping or the origin column changes every line's height, even out of view.
  useRemeasure(list, wrap, multi);

  const scrolled = () => {
    const el = scroller.current;
    if (!el) return;
    const atEnd =
      el.scrollHeight - el.scrollTop - el.clientHeight < NEAR_BOTTOM;
    if (atEnd !== follow) setFollow(atEnd);
    if (el.scrollTop < NEAR_TOP && more && olderState === "idle")
      void loadOlder();
  };

  const toggle = useCallback(
    (id: string) => {
      setOpen((was) => {
        const next = new Set(was);
        if (!next.delete(id)) next.add(id);
        return next;
      });
      setFollow(false);
    },
    [setFollow]
  );

  return (
    <div
      className="group relative"
      data-logs=""
      data-wrap={wrap ? "" : undefined}
    >
      <div
        className="h-[62svh] min-h-80 overflow-auto overscroll-contain rounded-card [overflow-anchor:none] border border-line bg-surface py-2 font-mono text-xs/5"
        role="log"
        aria-label={`${name} logs`}
        aria-live="off"
        // biome-ignore lint/a11y/noNoninteractiveTabindex: a scrolling log must take focus so the keyboard can scroll it
        tabIndex={0}
        ref={scroller}
        onScroll={scrolled}
      >
        {mode === "loading" && <Spinner />}
        {mode === "stored" && <StoredBar tail={tail} stored={stored} />}
        <Rows list={list} className="w-max min-w-full group-data-wrap:w-auto">
          {list.items.map((item) => {
            const row = shown[item.index];
            if (!row) return null;
            return (
              <StreamRow
                key={item.key}
                index={item.index}
                measure={list.measure}
                row={row}
                first={row === firstLive}
                query={deferredQuery}
                multi={multi}
                open={open.has(row.id)}
                onToggle={toggle}
              />
            );
          })}
        </Rows>
        {mode !== "loading" && shown.length === 0 && (
          <p className="p-6 text-center font-sans text-sm text-ink-muted">
            {rows.length
              ? "No lines match."
              : "No lines yet. New output from the container appears here."}
          </p>
        )}
      </div>
      <Appear
        show={!follow}
        className="absolute inset-x-0 bottom-3 mx-auto w-fit rounded-md shadow-lg"
      >
        <Button type="button" size="small" onClick={() => setFollow(true)}>
          <Icon name="download" />
          Jump to latest
        </Button>
      </Appear>
    </div>
  );
};
