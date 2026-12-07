import { countryOf } from "@/components/fleet";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";

type WorldMap = components["schemas"]["WorldMap"];
type Cell = components["schemas"]["BoardCell"];
type Deployment = components["schemas"]["Deployment"];

// A place servers stand in, as the world map groups them, and its country
// as an ISO alpha-2 code ("" when nothing says).
export type Place = { key: string; name: string; country: string };

// Each server's place, by server id. A server with no location has none.
// A place's country comes from its servers' labels, else its coordinates.
export const placesOf = (
  map: WorldMap | undefined,
  servers: { id: string; labels: Record<string, string> }[] = []
): Map<string, Place> => {
  const labels = new Map(servers.map((s) => [s.id, s.labels]));
  const out = new Map<string, Place>();
  for (const site of map?.sites ?? []) {
    const country = countryOf({
      labels: labels.get(site.servers[0]?.id ?? "") ?? {},
      latitude: site.lat,
      longitude: site.lng
    });
    const place = { key: site.key, name: site.name, country };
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

// A cell that needs a look: placed, but not running or not heard from.
export const troubled = (c: Cell): boolean => {
  return c.state === "missing" || c.state === "stale";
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
