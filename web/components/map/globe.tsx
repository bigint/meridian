"use client";

import { geoDistance, geoOrthographic, geoPath } from "d3-geo";
import { useRouter } from "next/navigation";
import { type MouseEvent, useMemo } from "react";
import { Icon, iconOf } from "@/components/icon";
import type { components } from "@/lib/api/schema";
import { pluralize } from "@/lib/text";
import { LabelCard, placeLabels, stateText } from "./labels";
import {
  type Center,
  MID,
  RAD,
  RADIUS,
  SIZE,
  SphereBack,
  useLand
} from "./sphere";
import { clampLat, useTurn } from "./use-turn";

export type WorldMap = components["schemas"]["WorldMap"];
type MapSite = components["schemas"]["MapSite"];
type GeoPoint = components["schemas"]["GeoPoint"];

// Where the globe first faces: the middle of every place and the hub.
const centerOf = (points: GeoPoint[]): Center => {
  let x = 0;
  let y = 0;
  let z = 0;
  for (const p of points) {
    x += Math.cos(p.lat * RAD) * Math.cos(p.lng * RAD);
    y += Math.cos(p.lat * RAD) * Math.sin(p.lng * RAD);
    z += Math.sin(p.lat * RAD);
  }
  const length = Math.hypot(x, y, z);
  if (length < 1e-6) {
    return { lng: points[0]?.lng ?? 10, lat: clampLat(points[0]?.lat ?? 25) };
  }
  return {
    lng: Math.atan2(y, x) / RAD,
    lat: clampLat(Math.asin(z / length) / RAD)
  };
};

const siteTitle = (site: MapSite): string => {
  return `${site.name}: ${pluralize(site.servers_count, "server")}, ${stateText(site).toLowerCase()}`;
};

// Several servers: how many. One: its state's icon, or an arrow while a
// deploy goes out.
const SiteMark = ({ site }: { site: MapSite }) => {
  if (site.servers_count > 1) {
    return (
      <text dy="0.35em" fontSize={10}>
        {site.servers_count}
      </text>
    );
  }
  const state =
    site.deploying && site.state === "in_sync" ? "deploying" : site.state;
  return (
    <g transform="translate(-5 -5)">
      <Icon name={iconOf(state)} size={10} />
    </g>
  );
};

// A plain left click: no modifier asking for a new tab or window.
const plainClick = (event: MouseEvent) =>
  event.button === 0 &&
  !event.metaKey &&
  !event.ctrlKey &&
  !event.shiftKey &&
  !event.altKey;

// The fleet on a globe: land as dots, every place where its servers are,
// lines between places that run the same service, and the hub's flows. Drag
// it, or use the arrow keys, to turn it; until then it turns slowly by
// itself, unless the system asks for less motion.
export const Globe = ({ map }: { map: WorldMap }) => {
  const router = useRouter();
  const { stage, center, dragged, handlers } = useTurn(() =>
    centerOf([
      ...map.sites.map((s) => ({ lat: s.lat, lng: s.lng })),
      ...(map.hub ? [map.hub] : [])
    ])
  );
  const { canvas, pixels } = useLand(center);

  const projection = useMemo(
    () =>
      geoOrthographic()
        .scale(RADIUS)
        .translate([MID, MID])
        .rotate([-center.lng, -center.lat])
        .clipAngle(90)
        .precision(0.3),
    [center]
  );
  const path = geoPath(projection);
  const line = (from: GeoPoint, to: GeoPoint) =>
    path({
      type: "LineString",
      coordinates: [
        [from.lng, from.lat],
        [to.lng, to.lat]
      ]
    }) ?? undefined;
  const facing = (p: GeoPoint) =>
    geoDistance([p.lng, p.lat], [center.lng, center.lat]) < Math.PI / 2 - 0.02;
  const point = (p: GeoPoint) => {
    const [x, y] = projection([p.lng, p.lat]) ?? [MID, MID];
    return { x, y };
  };

  const shown = map.sites
    .filter(facing)
    .map((site) => ({ site, ...point(site) }));
  const hub = map.hub && facing(map.hub) ? point(map.hub) : null;
  const labels = placeLabels(map, shown, hub, pixels);

  return (
    // biome-ignore lint/a11y/noNoninteractiveElementInteractions: the globe turns by drag and by arrow keys; its places are links inside it
    // biome-ignore lint/a11y/useSemanticElements: a globe that takes arrow keys, not a set of form controls
    <div
      ref={stage}
      role="group"
      aria-roledescription="globe"
      aria-label="Servers on a globe. Drag, or use the arrow keys, to turn it."
      // biome-ignore lint/a11y/noNoninteractiveTabindex: arrow keys turn the globe once it has focus
      tabIndex={0}
      className="relative mx-auto aspect-square w-full max-w-150 cursor-grab touch-pan-y select-none rounded-full focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-accent active:cursor-grabbing"
      {...handlers}
      onClickCapture={(event) => {
        // A drag that ends on a place doesn't open it.
        if (dragged.current) {
          event.preventDefault();
          event.stopPropagation();
          dragged.current = false;
          return;
        }
        // A place opens in the app, like every other link, rather than
        // loading the page afresh; a click asking for a new tab still gets
        // one.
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
      // A place is a link, which the browser would otherwise drag away.
      onDragStart={(event) => event.preventDefault()}
    >
      <SphereBack />
      <canvas ref={canvas} className="absolute inset-0 size-full text-accent" />
      {/* biome-ignore lint/a11y/useSemanticElements: a drawing whose places are links, not a set of form controls */}
      <svg
        className="absolute inset-0 size-full overflow-visible"
        viewBox={`0 0 ${SIZE} ${SIZE}`}
        role="group"
        aria-labelledby="globe-title"
        aria-describedby="globe-desc"
      >
        <title id="globe-title">Map of servers by location</title>
        <desc id="globe-desc">
          {pluralize(map.sites.length, "place")},{" "}
          {pluralize(map.links.length, "shared-service link")}
          {map.hub ? `, the Meridian hub in ${map.hub.name}` : ""}. The table
          below lists every place.
        </desc>
        <g data-map-links="">
          {map.links.map((link, i) => {
            const d = line(link.from, link.to);
            return d ? (
              <path
                // biome-ignore lint/suspicious/noArrayIndexKey: the links are redrawn whole on each read, never reordered
                key={i}
                d={d}
                strokeWidth={link.weight}
                data-tooltip={link.title}
              />
            ) : null;
          })}
        </g>
        {map.hub && (
          <>
            <g>
              {map.flows.map((flow, i) => {
                const d = line(flow.from, flow.to);
                return d ? (
                  <path
                    // biome-ignore lint/suspicious/noArrayIndexKey: the flows are redrawn whole on each read, never reordered
                    key={i}
                    d={d}
                    data-flow={flow.kind}
                    data-live={flow.live ? "" : undefined}
                    data-tooltip={flow.title}
                  />
                ) : null;
              })}
            </g>
            {hub && (
              <g
                className="fill-accent"
                transform={`translate(${hub.x} ${hub.y})`}
                data-tooltip={`${map.hub.name}: Meridian hub`}
              >
                <rect x="-7" y="-7" width="14" height="14" rx="3" />
              </g>
            )}
          </>
        )}
        <g>
          {shown.map(({ site, x, y }) => (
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
                <circle r={site.radius * 1.4} />
                <SiteMark site={site} />
              </g>
            </a>
          ))}
        </g>
      </svg>
      {labels.map((label) => (
        <LabelCard key={label.key} label={label} />
      ))}
    </div>
  );
};
