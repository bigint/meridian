import type { MouseEvent } from "react";
import { useWidth } from "@/components/charts/use-width";
import { Icon } from "@/components/icon";
import type { components } from "@/lib/api/schema";
import { useRouter } from "@/lib/navigation";
import { driftLook, type Look } from "@/lib/states";
import { pluralize } from "@/lib/text";

export type WorldMap = components["schemas"]["WorldMap"];
type MapSite = components["schemas"]["MapSite"];
type GeoPoint = { lat: number; lng: number };

// Same crop as /world.svg's land.
const W = 1000;
const NORTH = 84;
const SOUTH = -58;
const H = 394.4;

type Point = { x: number; y: number };

const project = (p: GeoPoint): Point => ({
  x: ((p.lng + 180) / 360) * W,
  y: ((NORTH - Math.min(NORTH, Math.max(SOUTH, p.lat))) / (NORTH - SOUTH)) * H
});

const arc = (a: Point, b: Point, bend: number): string => {
  const lift = Math.hypot(b.x - a.x, b.y - a.y) * bend;
  return `M${a.x} ${a.y} Q${(a.x + b.x) / 2} ${(a.y + b.y) / 2 - lift} ${b.x} ${b.y}`;
};

export const agentsLook = (site: MapSite): Look =>
  site.stale
    ? { ...driftLook("stale"), tone: "warn", label: "Silent" }
    : { ...driftLook("in_sync"), label: "Reporting" };

const siteTitle = (site: MapSite): string =>
  `${site.name}: ${pluralize(site.servers.length, "server")}, ${agentsLook(site).label.toLowerCase()}`;

const plainClick = (event: MouseEvent) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

export const World = ({ map }: { map: WorldMap }) => {
  const router = useRouter();
  const hub = map.hub ? project(map.hub) : null;
  // Names sized in viewBox units would shrink to a few px on a narrow card.
  const [box, px] = useWidth<HTMLDivElement>();
  const unit = W / px;
  return (
    // biome-ignore lint/a11y/noStaticElementInteractions: the places inside are links; this only routes their clicks in the app
    // biome-ignore lint/a11y/noNoninteractiveElementInteractions: as above
    // biome-ignore lint/a11y/useKeyWithClickEvents: the links inside take the keyboard themselves
    <div
      ref={box}
      onClick={(event) => {
        const place =
          event.target instanceof Element
            ? event.target.closest<SVGAElement>("a[data-site]")
            : null;
        const href = place?.getAttribute("href");
        if (href?.startsWith("/") && plainClick(event)) {
          event.preventDefault();
          router.push(href);
        }
      }}
    >
      {/* biome-ignore lint/a11y/useSemanticElements: a drawing whose places are links, not a set of form controls */}
      <svg
        className="h-auto w-full overflow-visible"
        viewBox={`0 0 ${W} ${H}`}
        role="group"
        aria-labelledby="world-title"
        aria-describedby="world-desc"
      >
        <title id="world-title">Map of servers by location</title>
        <desc id="world-desc">
          {pluralize(map.sites.length, "place")}
          {map.hub ? `, the Meridian hub in ${map.hub.name}` : ""}. The table
          below lists every place.
        </desc>
        <use href="/world.svg#land" className="text-line-strong" />
        {map.hub && hub && (
          <>
            <g>
              {map.flows.map((flow) => {
                const site = map.sites.find((s) => s.key === flow.site);
                return (
                  site && (
                    <path
                      key={flow.site}
                      d={arc(project(site), hub, -0.15)}
                      data-flow=""
                      data-live={flow.live ? "" : undefined}
                      data-tooltip={`${site.name}: agent reports ${flow.live ? "arriving" : "have stopped"}`}
                    />
                  )
                );
              })}
            </g>
            <g
              className="fill-accent"
              transform={`translate(${hub.x} ${hub.y})`}
              data-tooltip={`${map.hub.name}: Meridian hub`}
            >
              <rect x="-5" y="-5" width="10" height="10" rx="2" />
            </g>
          </>
        )}
        {map.sites.map((site) => {
          const { x, y } = project(site);
          const count = site.servers.length;
          return (
            <a
              key={site.key}
              href={site.href}
              data-site=""
              data-silent={site.stale ? "" : undefined}
              data-tooltip={siteTitle(site)}
              aria-label={siteTitle(site)}
            >
              <g transform={`translate(${x} ${y})`}>
                <circle r={site.radius} />
                {count > 1 ? (
                  <text dy="0.35em" fontSize={7}>
                    {count}
                  </text>
                ) : (
                  <g transform="translate(-3.5 -3.5)">
                    <Icon name={agentsLook(site).icon} size={7} />
                  </g>
                )}
                {site.stale && (
                  <text
                    data-label=""
                    x={site.radius + 4 * unit}
                    dy="0.35em"
                    fontSize={12 * unit}
                    strokeWidth={3 * unit}
                  >
                    {site.name}
                  </text>
                )}
              </g>
            </a>
          );
        })}
      </svg>
    </div>
  );
};

export const degrees = (text: string): number | null => {
  if (text.trim() === "") return null;
  const n = Number(text);
  return Number.isFinite(n) ? n : null;
};

export const MiniMap = ({
  latitude,
  longitude,
  what
}: {
  latitude: number | null;
  longitude: number | null;
  what: string;
}) => {
  const placed =
    latitude !== null &&
    longitude !== null &&
    Math.abs(latitude) <= 90 &&
    Math.abs(longitude) <= 180;
  const label = placed
    ? `${what} at ${Math.abs(latitude).toFixed(2)} ${latitude < 0 ? "S" : "N"}, ${Math.abs(longitude).toFixed(2)} ${longitude < 0 ? "W" : "E"}`
    : `No ${what.toLowerCase()} location yet`;
  const mark = placed ? project({ lat: latitude, lng: longitude }) : null;
  return (
    <svg
      role="img"
      aria-label={label}
      viewBox={`0 0 ${W} ${H}`}
      className="h-auto w-full max-w-72 shrink-0"
    >
      <use href="/world.svg#land" className="text-line-strong" />
      {mark && (
        <g transform={`translate(${mark.x} ${mark.y})`}>
          <circle r={28} className="fill-accent/20" />
          <rect
            x={-9}
            y={-9}
            width={18}
            height={18}
            rx={4}
            className="fill-accent stroke-canvas"
            strokeWidth={3}
          />
        </g>
      )}
    </svg>
  );
};
