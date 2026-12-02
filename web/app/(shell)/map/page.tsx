import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { Fragment } from "react"
import {
  Chip,
  Disclosure,
  StateBadge,
  StateIcon,
  VersionCell,
} from "@/components/board"
import { Icon, type IconName } from "@/components/icon"
import { AlertBox, Badge, PageHeader, TitledSection } from "@/components/page"
import type { components } from "@/lib/api/schema"
import { pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { LABELS, param, pathWith } from "@/lib/drift"
import { pluralize } from "@/lib/text"
import { Button, ButtonLink } from "@/components/ui/button"

export const metadata: Metadata = { title: "Map · Meridian" }

type MapSite = components["schemas"]["MapSite"]

const ATTENTION = ["missing", "drifted", "stray", "stale"]
const LEGEND_STATES = ["in_sync", "drifted", "missing", "stale"]
const KEYS = [
  "project",
  "app",
  "service",
  "region",
  "provider",
  "role",
] as const
const LABEL_KEYS = ["region", "provider", "role"] as const

function siteTitle(site: MapSite): string {
  const state = site.deploying
    ? "deploying"
    : (LABELS[site.state] ?? site.state).toLowerCase()
  return `${site.name}: ${pluralize(site.servers_count, "server")}, ${state}`
}

// Several servers: how many. One: its state's icon, or an arrow while a
// deploy goes out.
function SiteMark({ site }: { site: MapSite }) {
  if (site.servers_count > 1) {
    return (
      <text className="symbol" dy="0.35em">
        {site.servers_count}
      </text>
    )
  }
  const state =
    site.deploying && site.state === "in_sync" ? "deploying" : site.state
  return (
    <g transform="translate(-3.5 -3.5)">
      <Icon name={state as IconName} className="symbol" size={7} />
    </g>
  )
}

export default async function MapPage({
  searchParams,
}: {
  searchParams: Promise<Record<string, string | string[] | undefined>>
}) {
  const raw = await searchParams
  const query: Record<string, string | undefined> = {}
  for (const key of KEYS) query[key] = param(raw[key])
  const project = Number.parseInt(query.project ?? "", 10)
  const map = pageData(
    await (
      await api()
    ).GET("/api/map", {
      params: {
        query: {
          project:
            Number.isSafeInteger(project) && project > 0 ? project : undefined,
          app: query.app,
          service: query.service,
          region: query.region,
          provider: query.provider,
          role: query.role,
        },
      },
    }),
    "/map",
  )
  const at = (changes: Record<string, string | undefined>) =>
    pathWith("/map", query, changes)
  const apps = new Map(map.apps.map((a) => [a.id, a]))
  const servers = new Map(map.servers.map((s) => [s.id, s]))
  const servicesFilter = map.filters.service
  const problems = ATTENTION.map(
    (state) =>
      [state, map.sites.filter((s) => s.state === state).length] as const,
  ).filter(([, n]) => n > 0)
  const deploying = map.sites.filter((s) => s.deploying).length
  const serverCount = map.sites.reduce((n, s) => n + s.servers_count, 0)
  const filtered = Object.keys(map.filters).filter((k) => k !== "service")

  return (
    <div className="page--wide stack-l">
      <AutoRefresh />
      <PageHeader
        title="Map"
        meta={`${pluralize(serverCount, "server")} in ${pluralize(map.sites.length, "place")}${map.hub ? ` · Meridian runs in ${map.hub.name}` : ""}`}
      />

      <div
        className="flex flex-wrap items-center gap-1.5"
        role="group"
        aria-label="Apps and places"
      >
        {map.services.length >= 2 && map.services.length <= 8 && (
          <>
            <span className="me-1 text-xs text-ink-muted">App</span>
            <Chip
              label="All"
              count={map.services.length}
              current={!servicesFilter}
              href={at({ service: undefined })}
            />
            {map.services.map(({ service, count }) => (
              <Chip
                key={service}
                label={service}
                count={count}
                current={servicesFilter === service}
                href={at({
                  service: servicesFilter === service ? undefined : service,
                })}
              />
            ))}
            <span className="mx-1.5 h-5 w-px bg-line" aria-hidden="true"></span>
          </>
        )}
        {(problems.length > 0 || deploying > 0) && (
          <span className="me-1 text-xs text-ink-muted">Places</span>
        )}
        {problems.map(([state, n]) => (
          <Chip
            key={state}
            label={LABELS[state] ?? state}
            count={n}
            state={state}
          />
        ))}
        {deploying > 0 && (
          <Chip label="Deploying" count={deploying} state="deploying" />
        )}
        {problems.length === 0 && deploying === 0 && map.sites.length > 0 && (
          <Chip label="Every place matches Git" state="in_sync" />
        )}
      </div>

      <Disclosure summary="Filters" open={filtered.length > 0}>
        <form action="/map" method="get" className="filters">
          {servicesFilter && (
            <input type="hidden" name="service" value={servicesFilter} />
          )}
          <div className="field">
            <label htmlFor="app">App</label>
            <input
              type="search"
              id="app"
              name="app"
              defaultValue={query.app}
              placeholder="Service"
            />
          </div>
          <div className="field">
            <label htmlFor="project">Project</label>
            <select
              id="project"
              name="project"
              defaultValue={query.project ?? ""}
            >
              <option value="">All</option>
              {map.projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
          </div>
          {LABEL_KEYS.map((key) => (
            <div className="field" key={key}>
              <label htmlFor={key}>
                {key.charAt(0).toUpperCase() + key.slice(1)}
              </label>
              <select id={key} name={key} defaultValue={query[key] ?? ""}>
                <option value="">All</option>
                {(map.label_values[key] ?? []).map((v) => (
                  <option key={v} value={v}>
                    {v}
                  </option>
                ))}
              </select>
            </div>
          ))}
          <Button type="submit">Apply</Button>
          {Object.keys(map.filters).length > 0 && (
            <ButtonLink href="/map" variant="plain">
              Clear
            </ButtonLink>
          )}
        </form>
      </Disclosure>

      <figure className="world">
        <div className="world__frame">
          <svg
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
            <use href="/world.svg#land" className="world__land" />
            <g className="world__links">
              {map.links.map((link, i) => (
                <path
                  key={i}
                  d={link.d}
                  strokeWidth={link.weight}
                  data-tooltip={link.title}
                />
              ))}
            </g>
            {map.hub && (
              <>
                <g className="world__flows">
                  {map.flows.map((flow, i) => (
                    <path
                      key={i}
                      d={flow.d}
                      className={`flow ${flow.kind}${flow.live ? " live" : ""}`}
                      data-tooltip={flow.title}
                    />
                  ))}
                </g>
                <g
                  className="world__hub"
                  transform={`translate(${map.hub.x} ${map.hub.y})`}
                >
                  <rect x="-5" y="-5" width="10" height="10" rx="2" />
                </g>
              </>
            )}
            <g className="world__sites">
              {map.sites.map((site) => (
                <a
                  key={site.key}
                  href={site.href}
                  className={["site", site.state, site.deploying && "deploying"]
                    .filter(Boolean)
                    .join(" ")}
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
            <g className="world__labels" aria-hidden="true">
              {[map.hub?.label, ...map.sites.map((s) => s.label)].map(
                (label, i) =>
                  label ? (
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
                        textAnchor={label.anchor as "start" | "middle" | "end"}
                        className={i === 0 ? "hub" : undefined}
                      >
                        {label.text}
                      </text>
                    </Fragment>
                  ) : null,
              )}
            </g>
          </svg>
        </div>
        <figcaption className="world__legend">
          <span>
            <svg viewBox="0 0 24 8" aria-hidden="true">
              <path d="M1 4 H23" className="legend-link" />
            </svg>
            Runs the same app (thicker: more apps)
          </span>
          {map.hub && (
            <>
              <span>
                <svg viewBox="0 0 24 8" aria-hidden="true">
                  <path d="M1 4 H23" className="flow report live" />
                </svg>
                Agent reports, flowing in
              </span>
              <span>
                <svg viewBox="0 0 24 8" aria-hidden="true">
                  <path d="M1 4 H23" className="flow deploy live" />
                </svg>
                Deploy in progress, flowing out
              </span>
            </>
          )}
          <span>
            Worst state per place:{" "}
            {LEGEND_STATES.map((state) => (
              <StateBadge key={state} state={state} />
            ))}
          </span>
          <span>
            A number counts the servers at that spot. Places that need attention
            are named; hover over the others to see theirs.
          </span>
        </figcaption>
      </figure>

      {!map.hub && (
        <AlertBox>
          <p>
            <Link href="/settings/account">Set where Meridian runs</Link> to see
            agent reports and deploys flowing on the map.
          </p>
        </AlertBox>
      )}

      <TitledSection title="Places" count={map.sites.length}>
        <div className="table-wrap">
          <table className="table">
            <thead>
              <tr>
                <th scope="col">Place</th>
                <th scope="col">Region</th>
                <th scope="col">Running</th>
                <th scope="col">Agents</th>
              </tr>
            </thead>
            <tbody>
              {map.sites.map((site) => (
                <tr key={site.key}>
                  <th scope="row">
                    <Link href={site.href}>{site.name}</Link>
                  </th>
                  <td className="mono txt-small nowrap">
                    {site.regions || "–"}
                  </td>
                  <td>
                    <div className="flex flex-wrap gap-1">
                      {site.cells.map((cell) => (
                        <VersionCell
                          key={`${cell.app_id}-${cell.server_id}`}
                          cell={cell}
                          app={apps.get(cell.app_id)}
                          server={servers.get(cell.server_id)}
                        />
                      ))}
                    </div>
                  </td>
                  <td className="nowrap">
                    {site.stale ? (
                      <Badge>
                        <StateIcon state="stale" />
                        Silent
                      </Badge>
                    ) : (
                      "reporting"
                    )}
                  </td>
                </tr>
              ))}
              {map.sites.length === 0 && (
                <tr>
                  <td colSpan={4} className="table__empty">
                    No server has a location yet.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        {map.unlocated.length > 0 && (
          <p className="txt-small txt-muted">
            {pluralize(map.unlocated.length, "server")} without a location (
            {map.unlocated.slice(0, 5).join(", ")}
            {map.unlocated.length > 5 && "…"}). Add <code>lat=…,lng=…</code> to{" "}
            <code>MERIDIAN_LABELS</code> on their agent, or set it on the server
            page.
          </p>
        )}
      </TitledSection>
    </div>
  )
}
