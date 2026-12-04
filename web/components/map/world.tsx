"use client";

import { useRouter } from "next/navigation";
import type { MouseEvent } from "react";
import { useWidth } from "@/components/charts/use-width";
import { Icon, iconOf } from "@/components/icon";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { driftLook } from "@/lib/states";
import { pluralize } from "@/lib/text";

export type WorldMap = components["schemas"]["WorldMap"];
type MapSite = components["schemas"]["MapSite"];
type GeoPoint = components["schemas"]["GeoPoint"];

// Equirectangular, cropped to inhabited latitudes, the same crop as
// /world.svg's land.
const W = 1000;
const NORTH = 84;
const SOUTH = -58;
const H = 394.4;

const project = (p: GeoPoint) => ({
  x: ((p.lng + 180) / 360) * W,
  y: ((NORTH - Math.min(NORTH, Math.max(SOUTH, p.lat))) / (NORTH - SOUTH)) * H
});

// A gentle arc between two points; bend bows it up (positive) or down.
const arc = (from: GeoPoint, to: GeoPoint, bend: number): string => {
  const a = project(from);
  const b = project(to);
  const lift = Math.hypot(b.x - a.x, b.y - a.y) * bend;
  return `M${a.x} ${a.y} Q${(a.x + b.x) / 2} ${(a.y + b.y) / 2 - lift} ${b.x} ${b.y}`;
};

const stateOf = (site: MapSite) =>
  site.deploying && site.state === "in_sync" ? "deploying" : site.state;

const siteTitle = (site: MapSite): string =>
  `${site.name}: ${pluralize(site.servers_count, "server")}, ${driftLook(stateOf(site)).label.toLowerCase()}`;

// A plain left click: no modifier asking for a new tab or window.
const plainClick = (event: MouseEvent) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

// The land, the links between places that run the same service, the hub's
// flows, and every place. Places that need attention are named; the table
// below the map lists every place.
export const World = ({ map }: { map: WorldMap }) => {
  const router = useRouter();
  const hub = map.hub ? project(map.hub) : null;
  // Place names stay at screen size: the drawing scales with its card, so a
  // name sized in viewBox units would shrink to a few pixels on a narrow one.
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
          {pluralize(map.sites.length, "place")},{" "}
          {pluralize(map.links.length, "shared-service link")}
          {map.hub ? `, the Meridian hub in ${map.hub.name}` : ""}. The table
          below lists every place.
        </desc>
        <use href="/world.svg#land" className="text-line-strong" />
        <g data-map-links="">
          {map.links.map((link, i) => (
            <path
              // biome-ignore lint/suspicious/noArrayIndexKey: the links are redrawn whole on each read, never reordered
              key={i}
              d={arc(link.from, link.to, 0.15)}
              strokeWidth={link.weight}
              data-tooltip={link.title}
            />
          ))}
        </g>
        {map.hub && hub && (
          <>
            <g>
              {map.flows.map((flow, i) => (
                <path
                  // biome-ignore lint/suspicious/noArrayIndexKey: the flows are redrawn whole on each read, never reordered
                  key={i}
                  d={arc(flow.from, flow.to, -0.15)}
                  data-flow={flow.kind}
                  data-live={flow.live ? "" : undefined}
                  data-tooltip={flow.title}
                />
              ))}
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
          const state = stateOf(site);
          const named = state !== "in_sync";
          return (
            <a
              key={site.key}
              href={site.href}
              data-site=""
              data-state={site.state}
              data-deploying={site.deploying ? "" : undefined}
              data-tooltip={siteTitle(site)}
              aria-label={siteTitle(site)}
            >
              <g transform={`translate(${x} ${y})`}>
                <circle r={site.radius} />
                {site.servers_count > 1 ? (
                  <text dy="0.35em" fontSize={7}>
                    {site.servers_count}
                  </text>
                ) : (
                  <g transform="translate(-3.5 -3.5)">
                    <Icon name={iconOf(state)} size={7} />
                  </g>
                )}
                {named && (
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

// degrees reads a typed coordinate: null when blank or not a number.
export const degrees = (text: string): number | null => {
  if (text.trim() === "") return null;
  const n = Number(text);
  return Number.isFinite(n) ? n : null;
};

// A small world map that marks a latitude and longitude, as the hub is
// marked on the map. Nothing is marked without both, or out of range. What
// it marks, "Hub" or "Server", names the spot for screen readers.
export const MiniMap = ({
  latitude,
  longitude,
  what,
  className
}: {
  latitude: number | null;
  longitude: number | null;
  what: string;
  // Layout only: width, margin.
  className?: string;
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
      className={cx("h-auto w-full max-w-72 shrink-0", className)}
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
