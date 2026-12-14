import { useEffect, useId, useRef } from "react";
import { Flag } from "@/components/flag";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { ink, stateTone } from "@/components/ui/tone";
import type { BoardCell, BoardServer, DriftState } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { LABELS } from "@/lib/drift";
import { pluralize } from "@/lib/text";
import { usePopover } from "@/lib/use-popover";
import { shortId } from "@/lib/uuid";
import { type Place, troubled } from "./where";

const GAP = 6;
const GUTTER = 8;
// A hover waits this long to open or close the list, so the pointer can
// cross from the globe to the list.
const WAIT = 150;

const TINT: Partial<Record<DriftState, string>> = {
  missing: "bg-bad-soft",
  stale: "bg-warn-soft"
};

type Row = {
  id: string;
  name: string;
  place: Place | undefined;
  cell: BoardCell;
};

// By region, then by name; servers in no region last.
const rowsOf = (
  cells: BoardCell[],
  places: Map<string, Place>,
  servers: Map<string, BoardServer>
): Row[] =>
  cells
    .map((cell) => ({
      id: cell.server_id,
      name: servers.get(cell.server_id)?.name ?? shortId(cell.server_id),
      place: places.get(cell.server_id),
      cell
    }))
    .sort(
      (a, b) =>
        Number(!a.place) - Number(!b.place) ||
        (a.place?.name ?? "").localeCompare(b.place?.name ?? "") ||
        a.name.localeCompare(b.name)
    );

/**
 * A globe that lists, on hover or press, the servers a service runs on and
 * how each is doing. It shows amber when one is missing or stale.
 */
export const ServersGlobe = ({
  serviceId,
  serviceName,
  cells,
  places,
  servers,
  className
}: {
  serviceId: string;
  serviceName: string;
  cells: BoardCell[];
  places: Map<string, Place>;
  servers: Map<string, BoardServer>;
  // Where it sits: it must be positioned, for its amber dot.
  className: string;
}) => {
  const id = useId();
  const opener = useRef<HTMLButtonElement>(null);
  const list = usePopover<HTMLDivElement>("menu", opener);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const rows = rowsOf(cells, places, servers);
  const trouble = cells.some(troubled);
  const regions = new Set(rows.flatMap((r) => (r.place ? [r.place.key] : [])))
    .size;

  useEffect(() => () => clearTimeout(timer.current), []);

  // The canvas moves under it on a zoom, so it closes.
  useEffect(() => {
    if (!list.open) return;
    const wheel = (event: WheelEvent) => {
      if (!list.ref.current?.contains(event.target as Node)) list.close();
    };
    window.addEventListener("wheel", wheel, { capture: true, passive: true });
    return () => window.removeEventListener("wheel", wheel, { capture: true });
  }, [list.open, list.ref, list.close]);

  // Under the globe, its right edge near the globe's, kept on screen; above
  // it when there is no room below.
  const place = () => {
    const el = list.ref.current;
    const at = opener.current?.getBoundingClientRect();
    if (!el || !at) return;
    const width = el.offsetWidth;
    const height = el.offsetHeight;
    const left = Math.min(
      Math.max(at.right + 4 - width, GUTTER),
      window.innerWidth - GUTTER - width
    );
    const below = at.bottom + GAP;
    const top =
      below + height > window.innerHeight - GUTTER
        ? Math.max(at.top - GAP - height, GUTTER)
        : below;
    el.style.setProperty("left", `${Math.round(left)}px`);
    el.style.setProperty("top", `${Math.round(top)}px`);
  };

  const open = () => {
    clearTimeout(timer.current);
    list.show();
    place();
  };

  const hover = {
    onPointerEnter: (event: React.PointerEvent) => {
      if (event.pointerType === "touch") return;
      clearTimeout(timer.current);
      timer.current = setTimeout(open, WAIT);
    },
    onPointerLeave: (event: React.PointerEvent) => {
      if (event.pointerType === "touch") return;
      clearTimeout(timer.current);
      timer.current = setTimeout(list.close, WAIT);
    }
  };

  const label = `${serviceName} runs on ${pluralize(cells.length, "server")}${
    trouble ? ", not all of them well" : ""
  }`;

  return (
    <>
      <button
        ref={opener}
        type="button"
        data-canvas-item=""
        aria-label={label}
        aria-expanded={list.open}
        aria-controls={id}
        onClick={open}
        {...hover}
        className={cx(
          "inline-flex size-5 cursor-pointer items-center justify-center rounded border-0 bg-transparent p-0 hover:bg-raised",
          list.open && "bg-raised",
          trouble
            ? "text-warn"
            : list.open
              ? "text-ink"
              : "text-ink-muted hover:text-ink",
          className
        )}
      >
        <Icon name="globe" size={14} />
        {trouble && (
          <span
            className="absolute top-0.5 right-0.5 size-1.5 rounded-full bg-warn ring-[1.5px] ring-canvas"
            aria-hidden="true"
          />
        )}
      </button>
      <div
        ref={list.ref}
        id={id}
        popover="manual"
        role="dialog"
        aria-label={`${serviceName}'s servers`}
        {...hover}
        className="fixed m-0 w-70 origin-top-right rounded-lg border border-line bg-canvas text-start text-ink shadow-lg"
      >
        <div className="flex items-baseline justify-between gap-3 px-3 pt-2.5 pb-1.5">
          <span className="text-control font-semibold">
            On {pluralize(rows.length, "server")}
          </span>
          {regions > 0 && (
            <span className="text-2xs text-ink-faint">
              {pluralize(regions, "region")}
            </span>
          )}
        </div>
        <ul className="m-0 flex list-none flex-col px-1 pb-1">
          {rows.map((row, i) => {
            const first = i === 0 || row.place?.key !== rows[i - 1]?.place?.key;
            const state = row.cell.state;
            return (
              <li
                key={row.id}
                className={cx(
                  "grid h-6 grid-cols-[92px_minmax(0,1fr)_auto] items-center gap-x-2 rounded px-2",
                  TINT[state]
                )}
              >
                <span className="flex min-w-0 items-center gap-1.5 text-2xs text-ink-muted">
                  {first && row.place?.country && (
                    <Flag code={row.place.country} />
                  )}
                  {first && (
                    <span className="truncate">
                      {row.place?.name ?? "No region"}
                    </span>
                  )}
                </span>
                <Link
                  href={`/servers/${row.id}`}
                  className="truncate font-mono text-xs text-ink no-underline hover:underline"
                >
                  {row.name}
                </Link>
                <span
                  className={cx(
                    "inline-flex items-center gap-1 text-2xs",
                    ink[stateTone[state]]
                  )}
                >
                  <Icon name={state} size={12} />
                  {LABELS[state]}
                </span>
              </li>
            );
          })}
        </ul>
        <div className="border-t border-line p-1">
          <Link
            href={`/services/${serviceId}/settings/deploy`}
            className="flex h-7 items-center justify-between rounded px-2 text-xs text-ink no-underline hover:bg-raised"
          >
            Change servers
            <Icon name="next" size={14} className="text-ink-muted" />
          </Link>
        </div>
      </div>
    </>
  );
};
