import { useQuery } from "@tanstack/react-query";
import { useWidth } from "@/components/charts/use-width";
import { Flag } from "@/components/flag";
import { countryOf } from "@/components/fleet";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import {
  cloudflareLocation,
  cloudflareName,
  rayLocation
} from "@/lib/cloudflare-locations";
import { countryName } from "@/lib/country";

type Server = components["schemas"]["ServerSummary"];

// The world map's equirectangular drawing, the same as /world.svg's land.
const W = 1000;
const NORTH = 84;
const SOUTH = -58;
const H = 394.4;

const project = (lat: number, lng: number) => ({
  x: ((lng + 180) / 360) * W,
  y: ((NORTH - Math.min(NORTH, Math.max(SOUTH, lat))) / (NORTH - SOUTH)) * H
});

// The narrowest view, so two places a city apart don't fill the map, and
// the margin around the route, both in map units.
const MIN_SPAN = 140;
const MARGIN = 40;

// One stop on a request's way: the Cloudflare location that took it, or a
// node it passed. lat and lng are null for a stop with no known place.
type Stop = {
  kind: "cloudflare" | "node";
  name: string;
  detail: string;
  // Its country, as an ISO alpha-2 code: "" when unknown.
  country: string;
  lat: number | null;
  lng: number | null;
};

// A server's hop in a trace, as its proxy writes it: its region label, else
// its name, lowercase letters, digits and dashes only.
const hopOf = (server: Server): string =>
  (server.labels.region?.trim() || server.name.trim())
    .toLowerCase()
    .replace(/[^a-z0-9-]/g, "")
    .slice(0, 32);

const nodeStop = (hop: string, server: Server | undefined): Stop => ({
  kind: "node",
  name: server?.name ?? hop,
  detail: server && hopOf(server) !== server.name ? hop : "",
  country: server ? countryOf(server) : "",
  lat: server?.latitude ?? null,
  lng: server?.longitude ?? null
});

const cloudflareStop = (code: string): Stop => {
  const place = cloudflareLocation(code);
  return {
    kind: "cloudflare",
    name: cloudflareName(code),
    detail: place
      ? [place.city, countryName(place.country)].filter(Boolean).join(", ")
      : "",
    country: place?.country ?? "",
    lat: place?.lat ?? null,
    lng: place?.lng ?? null
  };
};

// A trace's parts, as the proxy writes them: lowercase letters, digits and
// dashes, and the ray, Cloudflare's hex id, last.
const HOP = /^[a-z0-9-]{1,32}$/;
const RAY = /^[0-9a-f]{16,64}$/i;

// An X-Meridian-Trace, `cf-lhr::edge-blr-01::edge-sin-01::<ray>`: the
// Cloudflare location, when the request came through Cloudflare, and the
// nodes it passed, the last the one that served it. null when it isn't one,
// as for a row stored before traces.
const parseTrace = (
  trace: string
): { cloudflare: string | null; nodes: string[] } | null => {
  const parts = trace.split("::");
  if (RAY.test(parts.at(-1) ?? "")) parts.pop();
  const first = parts[0] ?? "";
  const cloudflare = first.startsWith("cf-") ? first.slice(3) : null;
  if (cloudflare !== null) parts.shift();
  if (cloudflare === null && parts.length === 0) return null;
  if (cloudflare !== null && !HOP.test(cloudflare)) return null;
  if (!parts.every((part) => HOP.test(part))) return null;
  return { cloudflare, nodes: parts };
};

// The stops a request made, from its trace; for a request stored without
// one, the Cloudflare location its CF-Ray ends in, then the server that
// served it. The last node is always the server that served it.
const stopsOf = (
  trace: string,
  cfRay: string,
  servedBy: string,
  servers: Server[]
): Stop[] => {
  const served = servers.find((s) => s.id === servedBy);
  const parsed = parseTrace(trace);
  const code = rayLocation(cfRay).toLowerCase();
  const cloudflare = parsed ? parsed.cloudflare : code || null;
  const nodes = parsed?.nodes ?? [];
  const stops: Stop[] = cloudflare ? [cloudflareStop(cloudflare)] : [];
  if (nodes.length === 0) {
    if (served) stops.push(nodeStop(hopOf(served), served));
    return stops;
  }
  nodes.forEach((hop, i) => {
    const server =
      i === nodes.length - 1 && served
        ? served
        : servers.find((s) => s.live_node && hopOf(s) === hop);
    stops.push(nodeStop(hop, server));
  });
  return stops;
};

type Placed = Stop & { x: number; y: number };

// A gentle arc between two places, bowed up.
const arc = (a: Placed, b: Placed): string => {
  const lift = Math.hypot(b.x - a.x, b.y - a.y) * 0.2;
  return `M${a.x} ${a.y} Q${(a.x + b.x) / 2} ${(a.y + b.y) / 2 - lift} ${b.x} ${b.y}`;
};

// The view that fits every placed stop with a margin, in the map's shape.
const viewOf = (placed: Placed[]) => {
  const xs = placed.map((p) => p.x);
  const ys = placed.map((p) => p.y);
  const cx = (Math.min(...xs) + Math.max(...xs)) / 2;
  const cy = (Math.min(...ys) + Math.max(...ys)) / 2;
  const width = Math.min(
    W,
    Math.max(
      MIN_SPAN,
      Math.max(...xs) - Math.min(...xs) + 2 * MARGIN,
      ((Math.max(...ys) - Math.min(...ys) + 2 * MARGIN) * W) / H
    )
  );
  const height = (width * H) / W;
  const x = Math.min(W - width, Math.max(0, cx - width / 2));
  const y = Math.min(H - height, Math.max(0, cy - height / 2));
  return { x, y, width, height };
};

// Where a request went: the Cloudflare location that took it, then each
// node it passed, drawn on the map with the route between them, and listed
// below it. Nothing for a request that came past no Cloudflare location and
// was served by a server Meridian no longer knows.
export const RouteMap = ({
  trace,
  cfRay,
  servedBy
}: {
  trace: string;
  cfRay: string;
  servedBy: string;
}) => {
  const servers = useQuery(queries.servers());
  const [box, px] = useWidth<HTMLDivElement>();
  const stops = stopsOf(trace, cfRay, servedBy, servers.data?.servers ?? []);
  if (stops.length === 0) return null;
  const placed: Placed[] = stops.flatMap((stop) =>
    stop.lat !== null && stop.lng !== null
      ? [{ ...stop, ...project(stop.lat, stop.lng) }]
      : []
  );
  const view = placed.length > 0 ? viewOf(placed) : null;
  // Labels and marks stay at screen size whatever the view's zoom.
  const unit = view ? view.width / px : 1;
  const label = stops.map((s) => s.name).join(" to ");
  return (
    <section className="flex flex-col gap-2 px-4 pt-3 pb-4" aria-label="Route">
      <span className="text-xs font-medium text-ink-muted">Route</span>
      {view && (
        <div
          ref={box}
          className="overflow-hidden rounded-card border border-line bg-surface"
        >
          <svg
            role="img"
            aria-label={`Route: ${label}`}
            viewBox={`${view.x} ${view.y} ${view.width} ${view.height}`}
            className="block h-auto w-full"
          >
            {/* The land is a symbol: sized to the whole map, not the view. */}
            <use
              href="/world.svg#land"
              x={0}
              y={0}
              width={W}
              height={H}
              className="text-line-strong"
            />
            {placed.slice(1).map((to, i) => (
              <path
                // biome-ignore lint/suspicious/noArrayIndexKey: one leg per pair of stops, in order
                key={i}
                d={arc(placed[i] as Placed, to)}
                className="fill-none stroke-accent"
                strokeWidth={2}
                strokeLinecap="round"
                vectorEffect="non-scaling-stroke"
              />
            ))}
            {placed.map((stop, i) => (
              <g
                // biome-ignore lint/suspicious/noArrayIndexKey: stops are in order and may repeat a place
                key={i}
                transform={`translate(${stop.x} ${stop.y})`}
              >
                {stop.kind === "cloudflare" ? (
                  <circle
                    r={5 * unit}
                    className="fill-canvas stroke-accent"
                    strokeWidth={2}
                    vectorEffect="non-scaling-stroke"
                  />
                ) : (
                  <rect
                    x={-5 * unit}
                    y={-5 * unit}
                    width={10 * unit}
                    height={10 * unit}
                    rx={2 * unit}
                    className="fill-accent stroke-canvas"
                    strokeWidth={1.5}
                    vectorEffect="non-scaling-stroke"
                  />
                )}
                <text
                  x={9 * unit}
                  dy="0.35em"
                  fontSize={11 * unit}
                  strokeWidth={3 * unit}
                  paintOrder="stroke"
                  className="fill-ink stroke-canvas font-medium"
                >
                  {stop.name}
                </text>
              </g>
            ))}
          </svg>
        </div>
      )}
      <ol className="flex flex-col gap-1 text-xs">
        {stops.map((stop, i) => (
          <li
            // biome-ignore lint/suspicious/noArrayIndexKey: stops are in order and may repeat a place
            key={i}
            className="grid grid-cols-[84px_1fr] items-baseline gap-2"
          >
            <span className="text-ink-muted">
              {stop.kind === "cloudflare"
                ? "Cloudflare"
                : i === stops.length - 1
                  ? "Served by"
                  : "Via"}
            </span>
            <span className="min-w-0 [overflow-wrap:anywhere]">
              {stop.country && <Flag code={stop.country} className="me-1.5" />}
              <span className="font-mono text-ink">{stop.name}</span>
              {stop.detail && (
                <span className="text-ink-muted"> {stop.detail}</span>
              )}
              {stop.lat === null && (
                <span className="text-ink-faint"> no location</span>
              )}
            </span>
          </li>
        ))}
      </ol>
    </section>
  );
};
