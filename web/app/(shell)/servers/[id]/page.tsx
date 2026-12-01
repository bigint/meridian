import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { StateBadge, StateIcon, VersionCell } from "@/components/board"
import { Labels, PLACE_LABELS, Place } from "@/components/fleet"
import { Badge, PageHeader, TimeAgo, TitledSection } from "@/components/page"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { LiveServer } from "@/components/live-stats"
import { Icon } from "@/components/icon"
import { LocationForm } from "./location-form"

export const metadata: Metadata = { title: "Server · Meridian" }

export default async function ServerPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const server = pageData(
    await (await api()).GET("/api/servers/{id}", { params: { path: { id } } }),
    `/servers/${id}`,
  )
  const apps = new Map(server.board.apps.map((a) => [a.id, a]))
  const boardServer = server.board.servers.find((s) => s.id === server.id)
  // Every app here, not one board page of them.
  const cells = server.board.groups
    .flatMap((g) => g.cells)
    .sort((a, b) =>
      (apps.get(a.app_id)?.name ?? "").localeCompare(
        apps.get(b.app_id)?.name ?? "",
      ),
    )
  const located = server.latitude !== null && server.longitude !== null
  const hasLabels = Object.keys(server.labels).some(
    (k) => !PLACE_LABELS.includes(k),
  )

  return (
    <div className="page--wide stack-l">
      <AutoRefresh />
      <PageHeader
        title={server.name}
        meta={
          <>
            {server.stale ? (
              <span className="badge" data-state="stale">
                <StateIcon state="stale" />
                Silent
              </span>
            ) : !server.reporting ? (
              <Badge>No agent yet</Badge>
            ) : (
              <Badge tone="ok">Reporting</Badge>
            )}{" "}
            <Place server={server} />
          </>
        }
      />

      <div className="split">
        <LiveServer serverId={server.id}>
          <TitledSection title="Apps" count={cells.length}>
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">Running</th>
                    <th scope="col">App</th>
                    <th scope="col">State</th>
                    <th scope="col">Roles</th>
                  </tr>
                </thead>
                <tbody>
                  {cells.map((cell) => (
                    <tr key={cell.app_id}>
                      <td>
                        <VersionCell
                          cell={cell}
                          app={apps.get(cell.app_id)}
                          server={boardServer}
                        />
                      </td>
                      <th scope="row">
                        <Link href={`/apps/${cell.app_id}`}>
                          {apps.get(cell.app_id)?.name}
                        </Link>
                      </th>
                      <td>
                        <StateBadge state={cell.state} />
                      </td>
                      <td>{Object.keys(cell.role_states).join(", ")}</td>
                    </tr>
                  ))}
                  {cells.length === 0 && (
                    <tr>
                      <td colSpan={4} className="table__empty">
                        Nothing assigned here.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </TitledSection>

          <TitledSection title="Containers" count={server.placements.length}>
            <p className="txt-small txt-muted">
              What runs with Kamal labels, as the agent last reported it.
              Stopped containers Kamal keeps for rollback are left out.
            </p>
            <div className="table-wrap">
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">Container</th>
                    <th scope="col">Version</th>
                    <th scope="col">State</th>
                    <th scope="col" className="table__end">
                      CPU
                    </th>
                    <th scope="col" className="table__end">
                      Memory
                    </th>
                    <th scope="col" className="table__end">
                      Network
                      <span className="sr-only"> in and out per second</span>
                    </th>
                    <th scope="col">Started</th>
                    <th scope="col">
                      <span className="sr-only">Logs</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {server.placements.map((p) => (
                    <tr
                      key={p.id}
                      data-live-container={
                        p.state === "running" ? p.container_id : undefined
                      }
                    >
                      <td>
                        <div>
                          {p.app ? (
                            <Link href={`/apps/${p.app.id}`}>{p.service}</Link>
                          ) : (
                            p.service
                          )}
                          {p.kind !== "app" && (
                            <>
                              {" "}
                              <Badge>{p.kind}</Badge>
                            </>
                          )}
                          {p.role && (
                            <span className="txt-faint"> · {p.role}</span>
                          )}
                        </div>
                        <div
                          className="container-cell__name mono txt-small txt-faint"
                          data-tooltip={p.name}
                        >
                          {p.name}
                        </div>
                      </td>
                      <td className="mono txt-small">
                        {p.version?.slice(0, 12)}
                      </td>
                      <td className="nowrap">
                        {p.state}{" "}
                        {p.health === "unhealthy" ? (
                          <Badge tone="bad">unhealthy</Badge>
                        ) : (
                          p.health && (
                            <span className="txt-faint">· {p.health}</span>
                          )
                        )}
                      </td>
                      <td className="stat" aria-live="off">
                        <span className="stat__value" data-part="cpu">
                          —
                        </span>
                        <span className="meter" aria-hidden="true">
                          <span
                            className="meter__fill"
                            data-part="cpu-meter"
                          ></span>
                        </span>
                      </td>
                      <td className="stat stat--memory" aria-live="off">
                        <span className="stat__value" data-part="memory">
                          —
                        </span>
                        <span className="meter" aria-hidden="true">
                          <span
                            className="meter__fill"
                            data-part="memory-meter"
                          ></span>
                        </span>
                      </td>
                      <td className="stat stat--net" aria-live="off">
                        <span className="stat__value">
                          <span className="sr-only">In </span>
                          <Icon name="download" size={12} />
                          <span data-part="rx">—</span>
                        </span>
                        <span className="stat__value">
                          <span className="sr-only">Out </span>
                          <Icon name="upload" size={12} />
                          <span data-part="tx">—</span>
                        </span>
                      </td>
                      <td className="nowrap">
                        <TimeAgo time={p.started_at} />
                      </td>
                      <td>
                        <Link
                          href={`/placements/${p.id}/logs`}
                          prefetch={false}
                          className="btn btn--icon btn--plain btn--small"
                          aria-label={`Logs of ${p.name}`}
                          data-tooltip="Logs"
                        >
                          <Icon name="logs" />
                        </Link>
                      </td>
                    </tr>
                  ))}
                  {server.placements.length === 0 && (
                    <tr>
                      <td colSpan={8} className="table__empty">
                        No containers reported.
                      </td>
                    </tr>
                  )}
                </tbody>
              </table>
            </div>
          </TitledSection>
        </LiveServer>
        <aside className="split__aside" aria-label="Machine">
          <div className="panel">
            <TitledSection title="Machine">
              <div className="card">
                <div className="card__body">
                  <dl className="facts">
                    <dt>Hostname</dt>
                    <dd>
                      <code>{server.hostname}</code>
                    </dd>
                    <dt>Agent</dt>
                    <dd>{server.agent_version ?? "No agent yet"}</dd>
                    <dt>Last seen</dt>
                    <dd>
                      <TimeAgo time={server.last_seen_at} />
                    </dd>
                    <dt>Location</dt>
                    <dd>
                      {located ? (
                        `${server.latitude}, ${server.longitude}`
                      ) : (
                        <span className="txt-faint">not set</span>
                      )}
                    </dd>
                  </dl>
                </div>
              </div>
            </TitledSection>

            {hasLabels && (
              <TitledSection title="Labels">
                <div className="flex flex-wrap gap-xs">
                  <Labels labels={server.labels} />
                </div>
              </TitledSection>
            )}

            <TitledSection title="Location on the map">
              <LocationForm
                id={server.id}
                latitude={server.latitude}
                longitude={server.longitude}
              />
              <p className="txt-small txt-muted">
                An agent that reports <code>lat</code> and <code>lng</code>{" "}
                labels overrides this on its next snapshot.
              </p>
            </TitledSection>
          </div>
        </aside>
      </div>
    </div>
  )
}
