import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useLayoutEffect, useRef, useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { ConfirmButton } from "@/components/confirm-button";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { EmptyState } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { IconButton } from "@/components/ui/icon-button";
import { useAction } from "@/lib/api/action";
import { queries } from "@/lib/api/queries";
import type {
  BoardServer,
  ProjectDetail,
  ServiceLink,
  ServicePosition
} from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { useSearchParams, writeSearch } from "@/lib/navigation";
import { useCan } from "@/lib/role";
import { clearLayout, saveLayout } from "@/views/shell/projects/changes";
import {
  boundsOf,
  edgeOf,
  type Item,
  layersOf,
  type Point,
  placeCards,
  type Rect,
  rectOf,
  snap
} from "./canvas-layout";
import { CanvasNode, type ServiceRow } from "./canvas-node";
import { CanvasPanel } from "./canvas-panel";
import { useProject, useProjectCrumbs } from "./frame";
import { MAX_ZOOM, MIN_ZOOM, useViewport } from "./use-viewport";
import { type Place, placesOf } from "./where";

const MIN_HEIGHT = 320;
// A press that moves less than this, in screen pixels, is a click.
const DRAG = 4;
// The dots behind the cards, in canvas pixels.
const DOTS = 20;
const STEP = 1.25;
// A private name's label: its height and each letter's width, in canvas pixels.
const LABEL_H = 16;
const LABEL_CHAR = 6.7;

const tool =
  "inline-flex h-8 cursor-pointer items-center rounded-md border-0 bg-transparent text-ink-muted no-underline hover:bg-raised hover:text-ink";

// From its top to the bottom of the window.
const useFillHeight = <T extends HTMLElement>() => {
  const ref = useRef<T>(null);
  const [height, setHeight] = useState<number>();
  useLayoutEffect(() => {
    const fit = () => {
      const el = ref.current;
      if (!el) return;
      const top = el.getBoundingClientRect().top + window.scrollY;
      // Not innerHeight: on a phone that counts what the browser's bar covers.
      const tall = document.documentElement.clientHeight;
      setHeight(Math.max(MIN_HEIGHT, tall - top));
    };
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  });
  return [ref, height] as const;
};

const pick = (id: string | null) => {
  writeSearch((params) => {
    if (id) params.set("service", id);
    else params.delete("service");
  });
};

const Canvas = ({
  project,
  rows,
  links,
  places,
  servers
}: {
  project: ProjectDetail;
  rows: ServiceRow[];
  links: ServiceLink[];
  places: Map<string, Place>;
  servers: Map<string, BoardServer>;
}) => {
  const writes = useCan("member");
  const [frame, height] = useFillHeight<HTMLElement>();
  const { ref, view, panning, zoomTo, fit } = useViewport();
  const client = useQueryClient();
  const picked = useSearchParams().get("service");
  const [moving, setMoving] = useState<{ id: string; at: Point } | null>(null);
  // The click that ends a drag picks nothing.
  const dragged = useRef(false);
  const fitted = useRef(false);
  const refit = useRef(false);
  const key = queries.project(project.id).queryKey;
  const save = useAction({
    run: (positions: ServicePosition[]) => saveLayout(project.id, positions),
    alert: true
  });
  const tidy = useAction({
    run: () => clearLayout(project.id),
    alert: true
  });

  const items: Item[] = rows.map((r) => ({
    id: r.service.id,
    open: Boolean(r.service.domain),
    volume: Boolean(r.service.volume),
    layers: layersOf(r.cells.length, Boolean(r.service.volume)),
    position: r.service.position
  }));
  const byId = new Map(items.map((i) => [i.id, i]));
  const placed = placeCards(items, links);
  const at = (id: string): Point =>
    (moving?.id === id ? moving.at : placed.get(id)) ?? { x: 0, y: 0 };
  const box = boundsOf(items.map((i) => rectOf(i, at(i.id))));
  const saved = rows.some((r) => r.service.position);

  // Fit the cards in view once the canvas has its height, and after a tidy-up.
  useLayoutEffect(() => {
    if (height === undefined) return;
    if (fitted.current && !refit.current) return;
    fitted.current = true;
    refit.current = false;
    fit(box);
  });

  // Every card's spot is saved, so a new card never moves the others.
  const keep = (next: Map<string, Point>) => {
    const positions = items.flatMap((i) => {
      const p = next.get(i.id);
      return p
        ? [{ service_id: i.id, x: Math.round(p.x), y: Math.round(p.y) }]
        : [];
    });
    const spots = new Map(positions.map((p) => [p.service_id, p]));
    void client.cancelQueries({ queryKey: key, exact: true });
    client.setQueryData(key, (old) =>
      old
        ? {
            ...old,
            services: old.services.map((s) => {
              const p = spots.get(s.id);
              return p ? { ...s, position: { x: p.x, y: p.y } } : s;
            })
          }
        : old
    );
    save.mutate(positions, {
      onError: () => void client.invalidateQueries({ queryKey: key })
    });
  };

  const tidyUp = () => {
    refit.current = true;
    void client.cancelQueries({ queryKey: key, exact: true });
    client.setQueryData(key, (old) =>
      old
        ? {
            ...old,
            services: old.services.map((s) => ({ ...s, position: null }))
          }
        : old
    );
    tidy.mutate(undefined, {
      onError: () => void client.invalidateQueries({ queryKey: key })
    });
  };

  const startDrag = (id: string) => (event: React.PointerEvent) => {
    dragged.current = false;
    if (!writes || event.button !== 0) return;
    const from = placed.get(id);
    if (!from) return;
    const start = { x: event.clientX, y: event.clientY };
    const k = view.k;
    let to: Point | null = null;
    const move = (m: PointerEvent) => {
      if (!to && Math.hypot(m.clientX - start.x, m.clientY - start.y) < DRAG)
        return;
      to = {
        x: snap(from.x + (m.clientX - start.x) / k),
        y: snap(from.y + (m.clientY - start.y) / k)
      };
      setMoving({ id, at: to });
    };
    const up = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
      const end = to;
      if (!end) return;
      dragged.current = true;
      if (end.x !== from.x || end.y !== from.y) {
        keep(new Map(placed).set(id, end));
      }
      setMoving(null);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
  };

  const names = new Map(rows.map((r) => [r.service.id, r.service.name]));
  const edges = links.flatMap((l) => {
    const a = byId.get(l.from);
    const b = byId.get(l.to);
    if (!a || !b || l.from === l.to) return [];
    return [
      {
        key: `${l.from}-${l.to}`,
        to: l.to,
        near: picked === l.from || picked === l.to,
        ...edgeOf({ item: a, at: at(a.id) }, { item: b, at: at(b.id) })
      }
    ];
  });
  // Each reached service's private name, once, on its shortest line in that
  // has room for it: a label over a card or another label is left out.
  const cards = items.map((i) => rectOf(i, at(i.id)));
  const labels: { key: string; text: string; at: Point }[] = [];
  const taken: Rect[] = [];
  const clear = (r: Rect) =>
    ![...cards, ...taken].some(
      (o) =>
        r.x < o.x + o.w && o.x < r.x + r.w && r.y < o.y + o.h && o.y < r.y + r.h
    );
  for (const to of new Set(edges.map((e) => e.to))) {
    const text = `${names.get(to)?.toLowerCase()}.meridian.internal`;
    const fits = edges
      .filter((e) => e.to === to)
      .sort((a, b) => a.length - b.length)
      .map((e) => ({
        key: e.key,
        at: e.mid,
        box: {
          x: e.mid.x + 8,
          y: e.mid.y - LABEL_H / 2,
          w: text.length * LABEL_CHAR + 8,
          h: LABEL_H
        }
      }))
      .find((c) => clear(c.box));
    if (!fits) continue;
    taken.push(fits.box);
    labels.push({ key: fits.key, text, at: fits.at });
  }
  const selected = rows.find((r) => r.service.id === picked);

  return (
    <section
      ref={frame}
      aria-label="Services"
      className="relative overflow-hidden"
      style={{ height }}
    >
      <div
        ref={ref}
        className={cx(
          "absolute inset-0 touch-none overflow-hidden bg-surface bg-dots select-none",
          panning ? "cursor-grabbing" : "cursor-grab"
        )}
        style={{
          backgroundSize: `${DOTS * view.k}px ${DOTS * view.k}px`,
          backgroundPosition: `${view.x}px ${view.y}px`
        }}
      >
        <div
          className="absolute top-0 left-0 origin-top-left"
          style={{
            transform: `translate(${view.x}px, ${view.y}px) scale(${view.k})`
          }}
        >
          <svg
            className="pointer-events-none absolute top-0 left-0 max-w-none overflow-visible"
            width={1}
            height={1}
            aria-hidden="true"
          >
            {edges.map((e) => (
              <g
                key={e.key}
                className={
                  e.near
                    ? "fill-ink-muted stroke-ink-muted"
                    : "fill-ink-subtle stroke-ink-subtle"
                }
              >
                <path d={e.d} fill="none" strokeWidth={1.5} />
                <circle cx={e.end.x} cy={e.end.y} r={3} stroke="none" />
              </g>
            ))}
          </svg>
          {labels.map((l) => (
            <span
              key={l.key}
              className="pointer-events-none absolute -translate-y-1/2 bg-surface px-1 font-mono text-2xs whitespace-nowrap text-ink-muted"
              style={{ left: l.at.x + 8, top: l.at.y }}
            >
              {l.text}
            </span>
          ))}
          {rows.map((row) => {
            const id = row.service.id;
            return (
              <CanvasNode
                key={id}
                row={row}
                at={at(id)}
                places={places}
                servers={servers}
                selected={id === picked}
                lifted={moving?.id === id}
                onPointerDown={startDrag(id)}
                onClick={() => {
                  if (dragged.current) {
                    dragged.current = false;
                    return;
                  }
                  pick(id);
                }}
              />
            );
          })}
        </div>
      </div>

      <div className="absolute bottom-4 left-1/2 z-10 flex -translate-x-1/2 items-center gap-0.5 rounded-lg border border-line bg-canvas p-1 text-sm shadow-lg">
        {writes && (
          <>
            <Link
              href={`/projects/${project.id}/new`}
              className={cx(tool, "gap-1.5 px-2.5 font-medium text-ink")}
            >
              <Icon name="plus" />
              Add service
            </Link>
            <span className="mx-1 h-5 w-px bg-line" aria-hidden="true" />
          </>
        )}
        <IconButton
          icon="zoom-out"
          label="Zoom out"
          disabled={view.k <= MIN_ZOOM}
          onClick={() => zoomTo((k) => k / STEP)}
        />
        <button
          type="button"
          className={cx(tool, "w-12 justify-center tabular-nums")}
          aria-label={`Zoom ${Math.round(view.k * 100)}%: set to 100%`}
          data-tooltip="Zoom to 100%"
          onClick={() => zoomTo(() => 1)}
        >
          {Math.round(view.k * 100)}%
        </button>
        <IconButton
          icon="zoom-in"
          label="Zoom in"
          disabled={view.k >= MAX_ZOOM}
          onClick={() => zoomTo((k) => k * STEP)}
        />
        <span className="mx-1 h-5 w-px bg-line" aria-hidden="true" />
        <button
          type="button"
          className={cx(tool, "px-2.5")}
          onClick={() => fit(box)}
        >
          Fit
        </button>
        {writes && (
          <ConfirmButton
            message="Lay out every service again?"
            detail="The cards you moved go back to where Meridian puts them."
            confirmLabel="Tidy up"
            cancelLabel="Keep them"
            variant="plain"
            size="small"
            disabled={!saved || tidy.isPending}
            onConfirm={tidyUp}
          >
            Tidy up
          </ConfirmButton>
        )}
      </div>

      {selected && (
        <CanvasPanel
          key={selected.service.id}
          row={selected}
          places={places}
          servers={servers}
          onClose={() => pick(null)}
        />
      )}
    </section>
  );
};

export const ProjectCanvas = () => {
  const project = useProject();
  const writes = useCan("member");
  useProjectCrumbs();
  const services = project.services;
  const board = useQuery(queries.board({ project: project.id }));
  const map = useQuery(queries.map({}));
  const links = useQuery(queries.projectLinks(project.id));

  if (services.length === 0) {
    return (
      <div className="px-4 py-5 lg:px-8">
        <EmptyState
          title="No services yet"
          icon="apps"
          action={
            writes ? (
              <ButtonLink href={`/projects/${project.id}/new`}>
                Add a service
              </ButtonLink>
            ) : undefined
          }
        >
          {writes
            ? "Add one from a GitHub repo, which Meridian builds, or from an image."
            : "A Member or above can add one."}
        </EmptyState>
      </div>
    );
  }

  if (!board.data || !map.data || !links.data)
    return (
      <div className="px-4 py-5 lg:px-8">
        <Pending queries={[board, map, links]} />
      </div>
    );

  const cells = board.data.cells;
  const rows: ServiceRow[] = services.map((s) => ({
    service: s,
    cells: cells.filter((c) => c.service_id === s.id && c.state !== "stray")
  }));

  return (
    <>
      <AutoRefresh topics={[`project:${project.id}`, "fleet"]} />
      <Canvas
        project={project}
        rows={rows}
        links={links.data.links}
        places={placesOf(map.data, board.data.servers)}
        servers={new Map(board.data.servers.map((s) => [s.id, s]))}
      />
    </>
  );
};
