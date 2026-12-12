// Meridian's built-in regions (server/src/regions.rs): every server is in
// one, the nearest to its lat and lng labels.
const regions = [
  { city: "Virginia", lat: 39.04, lng: -77.49 },
  { city: "California", lat: 37.34, lng: -121.89 },
  { city: "Montreal", lat: 45.5, lng: -73.57 },
  { city: "São Paulo", lat: -23.55, lng: -46.63 },
  { city: "London", lat: 51.51, lng: -0.13 },
  { city: "Frankfurt", lat: 50.11, lng: 8.68 },
  { city: "Stockholm", lat: 59.33, lng: 18.07 },
  { city: "Dubai", lat: 25.2, lng: 55.27 },
  { city: "Johannesburg", lat: -26.2, lng: 28.05 },
  { city: "Bengaluru", lat: 12.97, lng: 77.59 },
  { city: "Singapore", lat: 1.35, lng: 103.82 },
  { city: "Tokyo", lat: 35.68, lng: 139.69 },
  { city: "Sydney", lat: -33.87, lng: 151.21 }
];

// The same crop and projection as /world.svg's land, which the app uses too.
const W = 1000;
const H = 394.4;
const NORTH = 84;
const SOUTH = -58;

const x = (lng: number) => ((lng + 180) / 360) * W;
const y = (lat: number) => ((NORTH - lat) / (NORTH - SOUTH)) * H;

// The world, its regions as dots, and the prime meridian: the line
// navigators measure every position against, as Meridian's record is the
// line it measures every server against. The line runs past the map's top
// and bottom.
export const World = () => (
  <div className="relative">
    <svg
      viewBox={`0 0 ${W} ${H}`}
      role="img"
      aria-label={`A world map with Meridian's ${regions.length} built-in regions`}
      className="relative h-auto w-full"
    >
      <use
        href="/world.svg#land"
        className="text-zinc-300 dark:text-zinc-700"
      />
      {regions.map((r) => (
        <g key={r.city} className="fill-(--color-chart-1)">
          <title>{r.city}</title>
          <circle cx={x(r.lng)} cy={y(r.lat)} r={8.5} opacity={0.18} />
          <circle cx={x(r.lng)} cy={y(r.lat)} r={4} />
        </g>
      ))}
    </svg>
    <div
      aria-hidden="true"
      className="absolute -top-6 -bottom-6 left-1/2 border-l-[1.5px] border-dashed border-zinc-400 dark:border-zinc-500"
    />
    <span
      aria-hidden="true"
      className="absolute -top-6 left-1/2 ml-2.5 font-mono text-xs text-fd-muted-foreground"
    >
      0°
    </span>
  </div>
);
