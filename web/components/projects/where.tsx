import { countryOf } from "@/components/fleet";
import type { WorldMap } from "@/lib/api/types";

export type Place = {
  key: string;
  name: string;
  country: string;
};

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

const NO_REGION: Place = { key: "", name: "No region", country: "" };

// Servers with no location come last, as "No region".
export const groupByPlace = (
  ids: string[],
  places: Map<string, Place>
): { place: Place; ids: string[] }[] => {
  const by = new Map<string, { place: Place; ids: string[] }>();
  const unplaced: string[] = [];
  for (const id of ids) {
    const place = places.get(id);
    if (!place) {
      unplaced.push(id);
      continue;
    }
    const group = by.get(place.key) ?? { place, ids: [] };
    group.ids.push(id);
    by.set(place.key, group);
  }
  const groups = [...by.values()].sort((a, b) =>
    a.place.name.localeCompare(b.place.name)
  );
  return unplaced.length > 0
    ? [...groups, { place: NO_REGION, ids: unplaced }]
    : groups;
};
