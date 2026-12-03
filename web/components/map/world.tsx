import { Fragment } from "react";
import { Icon, type IconName } from "@/components/icon";
import type { components } from "@/lib/api/schema";
import { LABELS } from "@/lib/drift";
import { pluralize } from "@/lib/text";

export type WorldMap = components["schemas"]["WorldMap"];
type MapSite = components["schemas"]["MapSite"];

const siteTitle = (site: MapSite): string => {
  const state = site.deploying
    ? "deploying"
    : (LABELS[site.state] ?? site.state).toLowerCase();
  return `${site.name}: ${pluralize(site.servers_count, "server")}, ${state}`;
};

// Several servers: how many. One: its state's icon, or an arrow while a
// deploy goes out.
const SiteMark = ({ site }: { site: MapSite }) => {
  if (site.servers_count > 1) {
    return (
      <text dy="0.35em" fontSize={7}>
        {site.servers_count}
      </text>
    );
  }
  const state =
    site.deploying && site.state === "in_sync" ? "deploying" : site.state;
  return (
    <g transform="translate(-3.5 -3.5)">
      <Icon name={state as IconName} size={7} />
    </g>
  );
};

// The land, the mesh between places that run the same app, the hub's flows
// and every place, drawn from the positions the API projected.
export const World = ({ map }: { map: WorldMap }) => {
  return (
    <svg
      className="h-auto w-full overflow-visible"
      viewBox={`0 0 ${map.width} ${map.height}`}
      role="img"
      aria-labelledby="world-title world-desc"
    >
      <title id="world-title">Servers on a world map</title>
      <desc id="world-desc">
        {pluralize(map.sites.length, "place")},{" "}
        {pluralize(map.links.length, "shared-app link")}. Places that need
        attention are named; the table below lists every place.
      </desc>
      <use href="/world.svg#land" className="text-raised" />
      <g data-map-links="">
        {map.links.map((link, i) => (
          <path
            // biome-ignore lint/suspicious/noArrayIndexKey: the links are redrawn whole on each read, never reordered
            key={i}
            d={link.d}
            strokeWidth={link.weight}
            data-tooltip={link.title}
          />
        ))}
      </g>
      {map.hub && (
        <>
          <g>
            {map.flows.map((flow, i) => (
              <path
                // biome-ignore lint/suspicious/noArrayIndexKey: the flows are redrawn whole on each read, never reordered
                key={i}
                d={flow.d}
                data-flow={flow.kind}
                data-live={flow.live ? "" : undefined}
                data-tooltip={flow.title}
              />
            ))}
          </g>
          <g
            className="fill-accent"
            transform={`translate(${map.hub.x} ${map.hub.y})`}
          >
            <rect x="-5" y="-5" width="10" height="10" rx="2" />
          </g>
        </>
      )}
      <g>
        {map.sites.map((site) => (
          <a
            key={site.key}
            href={site.href}
            data-site=""
            data-state={site.state}
            data-deploying={site.deploying ? "" : undefined}
            data-tooltip={siteTitle(site)}
            aria-label={siteTitle(site)}
          >
            <g transform={`translate(${site.x} ${site.y})`}>
              <circle r={site.radius} />
              <SiteMark site={site} />
            </g>
          </a>
        ))}
      </g>
      {/* biome-ignore lint/a11y/noAriaHiddenOnFocusable: the labels repeat the site links' names and hold nothing focusable */}
      <g data-map-labels="" aria-hidden="true">
        {[map.hub?.label, ...map.sites.map((s) => s.label)].map((label, i) =>
          label ? (
            // biome-ignore lint/suspicious/noArrayIndexKey: the labels are redrawn whole on each read, never reordered
            <Fragment key={i}>
              {label.leader && (
                <line
                  x1={label.leader[0]}
                  y1={label.leader[1]}
                  x2={label.x}
                  y2={label.y}
                />
              )}
              <text
                x={label.x}
                y={label.y}
                dy="0.35em"
                fontSize={10}
                textAnchor={label.anchor as "start" | "middle" | "end"}
                data-hub={i === 0 ? "" : undefined}
              >
                {label.text}
              </text>
            </Fragment>
          ) : null
        )}
      </g>
    </svg>
  );
};
