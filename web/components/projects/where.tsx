import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";

type WorldMap = components["schemas"]["WorldMap"];
type Cell = components["schemas"]["BoardCell"];
type Deployment = components["schemas"]["Deployment"];

// The world map's drawing, as /world.svg crops it: equirectangular,
// 84 N to 58 S (components/map/world.tsx).
const W = 1000;
const H = 394.4;
const NORTH = 84;
const SOUTH = -58;

// A place servers stand in, as the world map groups them, at its spot on
// the drawing.
export type Place = { key: string; name: string; x: number; y: number };

// Each server's place, by server id. A server with no location has none.
export const placesOf = (map: WorldMap | undefined): Map<string, Place> => {
  const out = new Map<string, Place>();
  for (const site of map?.sites ?? []) {
    const lat = Math.min(NORTH, Math.max(SOUTH, site.lat));
    const place = {
      key: site.key,
      name: site.name,
      x: ((site.lng + 180) / 360) * W,
      y: ((NORTH - lat) / (NORTH - SOUTH)) * H
    };
    for (const server of site.servers) out.set(server.id, place);
  }
  return out;
};

// A service's cells that are its own: the servers it is placed on. A stray
// one runs it without being asked to.
export const placedCells = (cells: Cell[]): Cell[] => {
  return cells.filter((c) => c.state !== "stray");
};

// The places a set of servers stand in, each with its servers, by name.
export const groupByPlace = (
  ids: string[],
  places: Map<string, Place>
): { place: Place; ids: string[] }[] => {
  const by = new Map<string, { place: Place; ids: string[] }>();
  for (const id of ids) {
    const place = places.get(id);
    if (!place) continue;
    const group = by.get(place.key) ?? { place, ids: [] };
    group.ids.push(id);
    by.set(place.key, group);
  }
  return [...by.values()].sort((a, b) =>
    a.place.name.localeCompare(b.place.name)
  );
};

// "5 servers in 4 places", or "1 server in Bengaluru" when there is one.
export const serversIn = (
  ids: string[],
  places: Map<string, Place>
): string => {
  const groups = groupByPlace(ids, places);
  const servers = pluralize(ids.length, "server");
  if (groups.length === 0) return servers;
  if (groups.length === 1) return `${servers} in ${groups[0]?.place.name}`;
  return `${servers} in ${pluralize(groups.length, "place")}`;
};

export type Dot = {
  key: string;
  x: number;
  y: number;
  tone: "ink" | "warn" | "info" | "wait";
};

const fill: Record<Dot["tone"], string> = {
  ink: "fill-ink",
  warn: "fill-warn",
  info: "fill-info",
  wait: "fill-ink-subtle"
};

// A small world map with a dot on each place: where a service runs, or
// where a deploy has reached. size is a dot's radius on the drawing, which
// is 1000 wide: 40 reads as about 4 px on a 56 px map.
export const PlacesMap = ({
  dots,
  label,
  size,
  className
}: {
  dots: Dot[];
  label: string;
  size: number;
  // Layout only: width.
  className?: string;
}) => {
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${W} ${H}`}
      className={cx("h-auto shrink-0 overflow-visible", className)}
    >
      <use href="/world.svg#land" className="text-line-strong" />
      {dots.map((d) => (
        <circle
          key={d.key}
          cx={d.x}
          cy={d.y}
          r={size}
          className={cx(fill[d.tone], "stroke-canvas")}
          strokeWidth={size / 3}
        />
      ))}
    </svg>
  );
};

// A cell that needs a look: placed, but not running or not heard from.
export const troubled = (c: Cell): boolean => {
  return c.state === "missing" || c.state === "stale";
};

// The dots of where a service runs: amber where it needs a look.
export const runDots = (cells: Cell[], places: Map<string, Place>): Dot[] => {
  return groupByPlace(
    cells.map((c) => c.server_id),
    places
  ).map(({ place, ids }) => ({
    key: place.key,
    x: place.x,
    y: place.y,
    tone: cells.some((c) => ids.includes(c.server_id) && troubled(c))
      ? "warn"
      : "ink"
  }));
};

// A deployment's version as the servers report it: its image's tag.
const tagOf = (image: string): string => {
  const name = image.split("@")[0] ?? image;
  const at = name.lastIndexOf(":");
  const tag = at < 0 ? "" : name.slice(at + 1);
  return tag.includes("/") ? "" : tag;
};

// How far a deploy has gone out: the servers already running its version,
// of the servers the service is placed on. Before it has an image nothing
// runs it yet.
export type Rollout = { live: string[]; waiting: string[] };

export const rolloutOf = (latest: Deployment, cells: Cell[]): Rollout => {
  const tag = latest.image ? tagOf(latest.image) : "";
  const live: string[] = [];
  const waiting: string[] = [];
  for (const c of placedCells(cells)) {
    if (tag && c.versions.includes(tag)) live.push(c.server_id);
    else waiting.push(c.server_id);
  }
  return { live, waiting };
};

// A rollout's dots: blue where its version runs everywhere in the place,
// grey where it is still on its way.
export const rolloutDots = (
  rollout: Rollout,
  places: Map<string, Place>
): Dot[] => {
  return groupByPlace([...rollout.live, ...rollout.waiting], places).map(
    ({ place, ids }) => ({
      key: place.key,
      x: place.x,
      y: place.y,
      tone: ids.every((id) => rollout.live.includes(id)) ? "info" : "wait"
    })
  );
};

// A rollout as one thin bar: its live share, then what's still to go.
export const RolloutBar = ({
  rollout,
  className
}: {
  rollout: Rollout;
  // Layout only: width.
  className?: string;
}) => {
  const live = rollout.live.length;
  const waiting = rollout.waiting.length;
  return (
    <span
      role="img"
      aria-label={`On ${live} of ${live + waiting} servers`}
      className={cx("flex h-1.5 gap-0.5", className)}
    >
      {live > 0 && (
        <span className="rounded-full bg-info" style={{ flex: live }} />
      )}
      {waiting > 0 && (
        <span
          className="rounded-full bg-line-strong"
          style={{ flex: waiting }}
        />
      )}
    </span>
  );
};
