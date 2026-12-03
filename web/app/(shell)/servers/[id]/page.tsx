import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { StateBadge, StateIcon, VersionCell } from "@/components/board"
import { Labels, PLACE_LABELS, Place } from "@/components/fleet"
import {
  AlertBox,
  Badge,
  PageHeader,
  TimeAgo,
  TitledSection,
} from "@/components/page"
import { ConfirmButton } from "@/components/confirm-button"
import { bodyOf } from "@/lib/api/action"
import { roleLabel } from "@/lib/nodes"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { LiveContainer, LiveServer } from "@/components/live-stats"
import { Icon } from "@/components/icon"
import { LocationForm } from "./location-form"
import { RoleForm, type BuildKey } from "./role-form"
import { acceptHostKey } from "../actions"
import { ButtonLink } from "@/components/ui/button"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"
import { Facts } from "@/components/ui/facts"
import { Card, CardBody } from "@/components/ui/card"
import { Panel, Split, SplitAside } from "@/components/ui/split"

export const metadata: Metadata = { title: "Server · Meridian" }

// Meridian's public build key, or why it has none: a 422 says it has no
// secrets key to keep one with.
function readBuildKey(result: {
  data?: { public_key: string }
  error?: unknown
  response: Response
}): BuildKey {
  if (result.data) return { publicKey: result.data.public_key }
  const message = bodyOf(result.error)?.error
  return {
    error:
      typeof message === "string"
        ? message
        : "Meridian can't show its build key right now.",
  }
}

export default async function ServerPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const client = await api()
  const server = pageData(
    await client.GET("/api/servers/{id}", { params: { path: { id } } }),
    `/servers/${id}`,
  )
  // Only the build server asks for the key: the first ask creates it.
  const buildKey =
    server.role === "build"
      ? readBuildKey(await client.GET("/api/build-key"))
      : null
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
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={server.name}
        meta={
          <>
            {server.stale ? (
              <Badge>
                <StateIcon state="stale" />
                Silent
              </Badge>
            ) : !server.reporting ? (
              <Badge>No agent yet</Badge>
            ) : (
              <Badge tone="ok">Reporting</Badge>
            )}{" "}
            <Place server={server} />
          </>
        }
      />

      {server.ssh_host_key_changed && (
        <AlertBox tone="bad" title="The build server's SSH host key changed">
          <p>
            Builds wait until you accept the new key. Accept it only if you know
            why it changed, such as a reinstalled server.
          </p>
          <form action={acceptHostKey.bind(null, server.id)}>
            <ConfirmButton
              variant="danger"
              size="small"
              message={`Trust the host key ${server.name} presents now? The next build pins it.`}
            >
              Accept the new host key
            </ConfirmButton>
          </form>
        </AlertBox>
      )}

      <Split>
        <LiveServer serverId={server.id}>
          <TitledSection title="Apps" count={cells.length}>
            <TableWrap>
              <Table>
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
                    <EmptyRow columns={4}>Nothing assigned here.</EmptyRow>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>

          <TitledSection title="Containers" count={server.placements.length}>
            <p className="text-xs text-ink-muted">
              What runs with Kaji labels, as the agent last reported it. Stopped
              containers Kaji keeps from earlier deploys are left out.
            </p>
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Container</th>
                    <th scope="col">Version</th>
                    <th scope="col">State</th>
                    <th scope="col" className="text-end">
                      CPU
                    </th>
                    <th scope="col" className="text-end">
                      Memory
                    </th>
                    <th scope="col" className="text-end">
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
                    <tr key={p.id}>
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
                            <span className="text-ink-faint"> · {p.role}</span>
                          )}
                        </div>
                        {/* The long Kaji container name, cut short with
                            the full name in its tooltip. */}
                        <div
                          className="max-w-56 truncate font-mono text-xs text-ink-faint"
                          data-tooltip={p.name}
                        >
                          {p.name}
                        </div>
                      </td>
                      <td className="font-mono text-xs">
                        {p.version?.slice(0, 12)}
                      </td>
                      <td className="whitespace-nowrap">
                        {p.state}{" "}
                        {p.health === "unhealthy" ? (
                          <Badge tone="bad">unhealthy</Badge>
                        ) : (
                          p.health && (
                            <span className="text-ink-faint">· {p.health}</span>
                          )
                        )}
                      </td>
                      <LiveContainer
                        containerId={
                          p.state === "running" ? p.container_id : null
                        }
                      />
                      <td className="whitespace-nowrap">
                        <TimeAgo time={p.started_at} />
                      </td>
                      <td>
                        <ButtonLink
                          href={`/placements/${p.id}/logs`}
                          prefetch={false}
                          variant="plain"
                          size="icon"
                          aria-label={`Logs of ${p.name}`}
                          data-tooltip="Logs"
                        >
                          <Icon name="logs" />
                        </ButtonLink>
                      </td>
                    </tr>
                  ))}
                  {server.placements.length === 0 && (
                    <EmptyRow columns={8}>No containers reported.</EmptyRow>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>
        </LiveServer>
        <SplitAside aria-label="Machine">
          <Panel>
            <TitledSection title="Machine">
              <Card>
                <CardBody>
                  <Facts>
                    <dt>Hostname</dt>
                    <dd>
                      <code>{server.hostname}</code>
                    </dd>
                    <dt>Agent</dt>
                    <dd>{server.agent_version ?? "No agent yet"}</dd>
                    <dt>Role</dt>
                    <dd>{roleLabel(server.role)}</dd>
                    <dt>Last seen</dt>
                    <dd>
                      <TimeAgo time={server.last_seen_at} />
                    </dd>
                    <dt>Location</dt>
                    <dd>
                      {located ? (
                        `${server.latitude}, ${server.longitude}`
                      ) : (
                        <span className="text-ink-faint">not set</span>
                      )}
                    </dd>
                  </Facts>
                </CardBody>
              </Card>
            </TitledSection>

            {hasLabels && (
              <TitledSection title="Labels">
                <div className="flex flex-wrap gap-1">
                  <Labels labels={server.labels} />
                </div>
              </TitledSection>
            )}

            <TitledSection title="Role">
              <RoleForm
                id={server.id}
                role={server.role}
                sshAddress={server.ssh_address}
                sshUser={server.ssh_user}
                sshPort={server.ssh_port}
                buildKey={buildKey}
              />
            </TitledSection>

            <TitledSection title="Location on the map">
              <LocationForm
                id={server.id}
                latitude={server.latitude}
                longitude={server.longitude}
              />
              <p className="text-xs text-ink-muted">
                An agent that reports <code>lat</code> and <code>lng</code>{" "}
                labels overrides this on its next snapshot.
              </p>
            </TitledSection>
          </Panel>
        </SplitAside>
      </Split>
    </div>
  )
}
