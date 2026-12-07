import { countryOf } from "@/components/fleet";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";

type WorldMap = components["schemas"]["WorldMap"];
type Cell = components["schemas"]["BoardCell"];

export type Place = { key: string; name: string; country: string };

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

export const placedCells = (cells: Cell[]): Cell[] => {
  return cells.filter((c) => c.state !== "stray");
};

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

export const troubled = (c: Cell): boolean => {
  return c.state === "missing" || c.state === "stale";
};
