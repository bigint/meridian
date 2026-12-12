import { formatValue } from "@/components/charts/format";
import { Flag } from "@/components/flag";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { Truncate } from "@/components/ui/text";
import type { BoardCell, Deployment, ServiceLink } from "@/lib/api/types";
import { cx } from "@/lib/cx";
import { deploymentLook, isBusy } from "@/lib/states";
import type { ServiceSummary } from "./data";
import { StateMark, serviceIcon } from "./service-parts";
import { groupByPlace, type Place, troubled } from "./where";

type Cell = BoardCell;

export interface ServiceRow {
  service: ServiceSummary;
  latest: Deployment | undefined;
  cells: Cell[];
}

// Past this many regions a card shows the first few and counts the rest.
const SHOWN_REGIONS = 4;
// Cards drawn behind a service in more than one region, at most.
const MAX_LAYERS = 2;
const LAYER = 8;

interface Region {
  place: Place;
  ids: string[];
  trouble: number;
  // On a deploy's way out: whether every server here runs its version.
  done: boolean | null;
}

// The version a deployment's image carries, as servers report it.
const tagOf = (image: string): string => {
  const name = image.split("@")[0] ?? image;
  const at = name.lastIndexOf(":");
  const tag = at < 0 ? "" : name.slice(at + 1);
  return tag.includes("/") ? "" : tag;
};

const regionsOf = (row: ServiceRow, places: Map<string, Place>): Region[] => {
  const { service, latest, cells } = row;
  const deploying = isBusy(service.status) && latest && isBusy(latest.status);
  const tag = deploying && latest.image ? tagOf(latest.image) : "";
  const byId = new Map(cells.map((c) => [c.server_id, c]));
  return (
    groupByPlace(
      cells.map((c) => c.server_id),
      places
    )
      .map(({ place, ids }) => {
        const here = ids.flatMap((id) => byId.get(id) ?? []);
        return {
          place,
          ids,
          trouble: here.filter(troubled).length,
          done: deploying
            ? Boolean(tag) && here.every((c) => c.versions.includes(tag))
            : null
        };
      })
      // A region with a server down first, then the most servers: with many
      // regions only the first few show.
      .sort(
        (a, b) =>
          Number(b.trouble > 0) - Number(a.trouble > 0) ||
          b.ids.length - a.ids.length ||
          a.place.name.localeCompare(b.place.name)
      )
  );
};

const layersOf = (row: ServiceRow, places: Map<string, Place>): number =>
  Math.min(Math.max(regionsOf(row, places).length - 1, 0), MAX_LAYERS);

// One region: its flag and how many of the service's servers are there.
const RegionChip = ({ region }: { region: Region }) => {
  const { place, ids, trouble, done } = region;
  return (
    <span
      className={cx(
        "inline-flex h-5.5 shrink-0 items-center gap-1 rounded-md border bg-surface px-1.5 font-mono text-[11px]",
        done === true && "border-info-line text-info",
        done === false && "border-dashed border-line-strong",
        done === null && (trouble > 0 ? "border-warn-line" : "border-line")
      )}
    >
      {place.country && <Flag code={place.country} />}×{ids.length}
      {trouble > 0 && (
        <span className="size-1.5 rounded-full bg-warn" aria-hidden="true" />
      )}
    </span>
  );
};

// Where a service runs, on its card: a chip per region, or the one
// region's name beside its chip.
const RegionChips = ({ regions }: { regions: Region[] }) => {
  if (regions.length === 0) {
    return <span className="text-xs text-ink-muted">Nowhere yet</span>;
  }
  const shown =
    regions.length > SHOWN_REGIONS
      ? regions.slice(0, SHOWN_REGIONS - 1)
      : regions;
  const rest = regions.length - shown.length;
  return (
    <span className="flex min-w-0 items-center gap-1.5 overflow-hidden text-xs text-ink-muted">
      {shown.map((r) => (
        <RegionChip key={r.place.key} region={r} />
      ))}
      {rest > 0 && (
        <span
          className={cx(
            "inline-flex h-5.5 shrink-0 items-center rounded-md border bg-surface px-1.5 font-mono text-[11px]",
            regions.slice(shown.length).some((r) => r.trouble > 0)
              ? "border-warn-line"
              : "border-line"
          )}
        >
          +{rest}
        </span>
      )}
      {regions.length === 1 && (
        <span className="truncate">{regions[0]?.place.name}</span>
      )}
    </span>
  );
};

const CARD_W = 264;
const CARD_H = 112;
const GAP_X = 80;
const GAP_Y = 80;
const PILL_H = 28;
const EDGE = 16;
const PER_ROW = 4;
// A service's volume: a box under its card (and under its stack).
const VOLUME_H = 44;
const VOLUME_GAP = 16;
const VOLUME_ROOM = VOLUME_GAP + VOLUME_H;

interface Box {
  x: number;
  y: number;
}

const layout = (rows: ServiceRow[], links: ServiceLink[]) => {
  const ids = rows.map((r) => r.service.id);
  const open = new Set(
    rows.filter((r) => r.service.domain).map((r) => r.service.id)
  );
  const depth = new Map(ids.map((id) => [id, 0]));
  // As many passes as services: a loop stops growing past it.
  for (let pass = 0; pass < ids.length; pass++) {
    for (const l of links) {
      if (open.has(l.to) || l.from === l.to) continue;
      const next = Math.min((depth.get(l.from) ?? 0) + 1, ids.length - 1);
      if (next > (depth.get(l.to) ?? 0)) depth.set(l.to, next);
    }
  }
  const layers: string[][] = [];
  for (const id of ids) {
    const d = depth.get(id) ?? 0;
    layers[d] = [...(layers[d] ?? []), id];
  }
  const lines: string[][] = [];
  const column = new Map<string, number>();
  for (const layer of layers.filter(Boolean)) {
    const pull = (id: string) => {
      const from = links
        .filter((l) => l.to === id && column.has(l.from))
        .map((l) => column.get(l.from) ?? 0);
      return from.length
        ? from.reduce((a, b) => a + b, 0) / from.length
        : Number.POSITIVE_INFINITY;
    };
    const inRow = (id: string) =>
      links.filter((l) => l.from === id && layer.includes(l.to)).length;
    const sorted = [...layer].sort(
      (a, b) => pull(a) - pull(b) || inRow(b) - inRow(a)
    );
    for (let i = 0; i < sorted.length; i += PER_ROW) {
      const line = sorted.slice(i, i + PER_ROW);
      line.forEach((id, j) => {
        column.set(id, j + (PER_ROW - line.length) / 2);
      });
      lines.push(line);
    }
  }
  const widest = Math.max(1, ...lines.map((l) => l.length));
  const width = widest * CARD_W + (widest - 1) * GAP_X + EDGE * 2;
  const top = open.size > 0 ? EDGE + PILL_H + 32 : EDGE;
  const withVolume = new Set(
    rows.filter((r) => r.service.volume).map((r) => r.service.id)
  );
  const boxes = new Map<string, Box>();
  let y = top;
  for (const line of lines) {
    const span = line.length * CARD_W + (line.length - 1) * GAP_X;
    const left = (width - span) / 2;
    line.forEach((id, j) => {
      boxes.set(id, { x: left + j * (CARD_W + GAP_X), y });
    });
    // A row with a volume in it is taller, so the next row moves down.
    const extra = line.some((id) => withVolume.has(id))
      ? VOLUME_ROOM + MAX_LAYERS * LAYER
      : 0;
    y += CARD_H + extra + GAP_Y;
  }
  const height = y - GAP_Y + EDGE;
  return { boxes, width, height };
};

// Straight segments only: down out of the bottom of one card (below its
// stack), across halfway to the next row, and down into the other; or
// across between their sides when they share a row.
const route = (a: Box, b: Box, below: number): string => {
  if (b.y > a.y) {
    const x1 = a.x + CARD_W / 2;
    const x2 = b.x + CARD_W / 2;
    const y1 = a.y + CARD_H + below;
    const mid = b.y - GAP_Y / 2 + LAYER;
    return x1 === x2
      ? `M${x1} ${y1} V${b.y}`
      : `M${x1} ${y1} V${mid} H${x2} V${b.y}`;
  }
  const right = b.x > a.x;
  const y = a.y + CARD_H / 2;
  return `M${right ? a.x + CARD_W : a.x} ${y} H${right ? b.x : b.x + CARD_W}`;
};

const shortSource = (service: ServiceRow["service"]): string => {
  const src = service.source;
  if (src.kind === "image") return src.image ?? "";
  return src.root_dir && src.root_dir !== "/"
    ? src.root_dir
    : (src.branch ?? "");
};

const Node = ({
  row,
  box,
  places
}: {
  row: ServiceRow;
  box: Box;
  places: Map<string, Place>;
}) => {
  const { service, latest } = row;
  const busy = isBusy(service.status);
  const version = latest?.commit_sha?.slice(0, 7);
  const regions = regionsOf(row, places);
  const layers = layersOf(row, places);
  return (
    <div
      className="group absolute"
      style={{ left: box.x, top: box.y, width: CARD_W, height: CARD_H }}
    >
      {Array.from({ length: layers }, (_, i) => layers - i).map((depth) => (
        <div
          key={depth}
          aria-hidden="true"
          className={cx(
            "absolute rounded-lg border bg-canvas",
            depth === 1 ? "border-line-strong" : "border-line"
          )}
          style={{
            left: depth * LAYER,
            top: depth * LAYER,
            width: CARD_W - depth * LAYER * 2,
            height: CARD_H
          }}
        />
      ))}
      <div
        className={cx(
          "absolute inset-0 flex flex-col gap-1.5 rounded-lg border bg-canvas p-3 text-start transition-colors",
          busy
            ? "border-info-line"
            : regions.length === 0
              ? "border-dashed border-line-strong"
              : "border-line-strong group-hover:border-ink-subtle"
        )}
      >
        <Link
          href={`/services/${service.id}`}
          className="absolute inset-0 rounded-lg"
          aria-label={`Open ${service.name}`}
        />
        <span className="flex items-center gap-2 text-sm">
          <Icon name={serviceIcon(service)} className="text-ink-muted" />
          <span className="truncate font-semibold">{service.name}</span>
          <span className="relative ms-auto flex items-center gap-1.5 text-xs">
            {isBusy(service.status) && (
              <span className="text-info">
                {deploymentLook(service.status).label}
              </span>
            )}
            <StateMark service={service} />
          </span>
        </span>
        <Truncate
          text={[shortSource(service), version].filter(Boolean).join(" · ")}
          mono
          className="text-xs text-ink-muted"
        />
        <span className="mt-auto">
          <RegionChips regions={regions} />
        </span>
      </div>
    </div>
  );
};

export const ServicesFlow = ({
  rows,
  links,
  places
}: {
  rows: ServiceRow[];
  links: ServiceLink[];
  places: Map<string, Place>;
}) => {
  const { boxes, width, height } = layout(rows, links);
  const stacked = new Map(
    rows.map((r) => [r.service.id, layersOf(r, places) * LAYER])
  );
  // Lines leave from under the volume box, when there is one.
  const below = new Map(
    rows.map((r) => [
      r.service.id,
      (stacked.get(r.service.id) ?? 0) + (r.service.volume ? VOLUME_ROOM : 0)
    ])
  );
  const drawn = links.flatMap((l) => {
    const a = boxes.get(l.from);
    const b = boxes.get(l.to);
    return a && b && l.from !== l.to
      ? [{ link: l, d: route(a, b, below.get(l.from) ?? 0) }]
      : [];
  });
  return (
    <div className="relative m-auto shrink-0" style={{ width, height }}>
      <svg
        className="pointer-events-none absolute inset-0 overflow-visible"
        width={width}
        height={height}
        aria-hidden="true"
      >
        <defs>
          <marker
            id="flow-head"
            viewBox="0 0 10 10"
            refX="9"
            refY="5"
            markerWidth="7"
            markerHeight="7"
            orient="auto-start-reverse"
          >
            <path d="M0 0L10 5L0 10z" className="fill-ink-subtle" />
          </marker>
        </defs>
        {drawn.map(({ link, d }) => (
          <path
            key={`${link.from}-${link.to}`}
            d={d}
            fill="none"
            strokeWidth={1.5}
            strokeLinejoin="round"
            markerEnd="url(#flow-head)"
            className="stroke-ink-subtle"
          />
        ))}
        {rows.map(({ service }) => {
          const box = boxes.get(service.id);
          if (!box || !service.domain) return null;
          const x = box.x + CARD_W / 2;
          return (
            <path
              key={service.id}
              d={`M${x} ${box.y - 32} L${x} ${box.y}`}
              strokeWidth={1.5}
              markerEnd="url(#flow-head)"
              className="stroke-ink-subtle"
            />
          );
        })}
        {rows.map(({ service }) => {
          const box = boxes.get(service.id);
          if (!box || !service.volume) return null;
          const x = box.x + CARD_W / 2;
          const from = box.y + CARD_H + (stacked.get(service.id) ?? 0);
          return (
            <path
              key={`volume-${service.id}`}
              d={`M${x} ${from} V${from + VOLUME_GAP}`}
              strokeWidth={1.5}
              strokeDasharray="3 3"
              className="stroke-ink-subtle"
            />
          );
        })}
      </svg>
      {rows.map(({ service }) => {
        const box = boxes.get(service.id);
        const volume = service.volume;
        if (!box || !volume) return null;
        return (
          <Link
            key={`volume-${service.id}`}
            href={`/services/${service.id}/volume`}
            aria-label={`${service.name}'s volume at ${volume.path}`}
            className="absolute flex items-center gap-2 rounded-lg border border-line-strong bg-canvas px-3 text-xs text-ink-muted no-underline hover:border-ink-subtle"
            style={{
              left: box.x,
              top: box.y + CARD_H + (stacked.get(service.id) ?? 0) + VOLUME_GAP,
              width: CARD_W,
              height: VOLUME_H
            }}
          >
            <Icon name="disk" size={14} className="shrink-0" />
            <span className="truncate font-mono text-ink">{volume.path}</span>
            <span className="ms-auto shrink-0 tabular-nums">
              {volume.used_bytes === null ? (
                <Icon
                  name="spinner"
                  size={14}
                  className="motion-safe:animate-spin"
                />
              ) : (
                formatValue(volume.used_bytes, "bytes")
              )}
            </span>
          </Link>
        );
      })}
      {rows.map(({ service }) => {
        const box = boxes.get(service.id);
        if (!box || !service.domain) return null;
        return (
          <a
            key={service.id}
            href={`https://${service.domain}`}
            target="_blank"
            rel="noreferrer"
            className="absolute flex items-center gap-2 rounded-md bg-surface px-2.5 text-xs text-ink-muted hover:text-ink"
            style={{
              left: box.x,
              top: box.y - 32 - PILL_H,
              width: CARD_W,
              height: PILL_H
            }}
          >
            <Icon name="globe" size={14} />
            <span className="truncate text-ink">{service.domain}</span>
          </a>
        );
      })}
      {rows.map((row) => {
        const box = boxes.get(row.service.id);
        if (!box) return null;
        return (
          <Node key={row.service.id} row={row} box={box} places={places} />
        );
      })}
    </div>
  );
};
