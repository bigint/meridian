import { useEffect, useRef } from "react";
import { Icon } from "@/components/icon";
import { Button } from "@/components/ui/button";
import type { OlderState } from "@/lib/logs/tail";
import type { Source } from "./filters";

interface Older {
  more: boolean;
  state: OlderState;
  load: () => void;
}

export const useOlderOnView = (
  scroller: React.RefObject<HTMLElement | null>,
  older: Older
) => {
  const end = useRef<HTMLTableRowElement>(null);
  const { more, state, load } = older;

  useEffect(() => {
    const target = end.current;
    const root = scroller.current;
    if (!target || !root || !more || state !== "idle") return;
    const watch = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) load();
      },
      { root, rootMargin: "200px" }
    );
    watch.observe(target);
    return () => watch.disconnect();
  }, [scroller, more, state, load]);
  return end;
};

export const TableHeader = ({ source }: { source: Source }) => (
  <thead>
    <tr className="cells:sticky cells:top-0 cells:z-10 cells:border-b cells:border-line cells:bg-surface cells:px-3 cells:py-2 cells:text-start cells:text-xs cells:font-medium cells:text-ink-muted">
      <th scope="col" className="w-44 ps-4!">
        Timestamp (UTC)
      </th>
      <th scope="col" className="w-26">
        Service
      </th>
      <th scope="col" className="pe-4!">
        {source === "http" ? "Request" : "Message"}
      </th>
    </tr>
  </thead>
);

export const TableTail = ({
  end,
  count,
  empty,
  oldest,
  older
}: {
  end: React.RefObject<HTMLTableRowElement | null>;
  count: number;
  empty: string;
  oldest: string | null;
  older: Older;
}) => {
  const { more, state, load } = older;
  return (
    <>
      {count === 0 && (
        <tr>
          <td colSpan={3}>
            <div className="flex flex-col items-center gap-2 px-4 py-10 text-center text-ink-muted">
              <Icon name="search" size={20} />
              <span>{empty}</span>
            </div>
          </td>
        </tr>
      )}
      {oldest && count > 0 && (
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
            {state === "failed" ? (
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
    </>
  );
};
