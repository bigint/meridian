import type { Metadata } from "next"
import Link from "next/link"
import { AutoRefresh } from "@/components/auto-refresh"
import { Icon } from "@/components/icon"
import { redirect } from "next/navigation"
import {
  Disclosure,
  StateBadge,
  VersionCell,
  type BoardCell,
} from "@/components/board"
import { CodeBlock } from "@/components/code-block"
import { Avatar } from "@/components/avatar"
import { Place, shortVersion } from "@/components/fleet"
import {
  Badge,
  EmptyState,
  PageHeader,
  TimeAgo,
  TitledSection,
} from "@/components/page"
import type { components } from "@/lib/api/schema"
import { idParam, pageData } from "@/lib/api/page"
import { api } from "@/lib/api/server"
import { pluralize } from "@/lib/text"
import { ConfirmButton } from "@/components/confirm-button"
import { rollBack } from "../actions"
import { DeployPanel } from "./deploy-panel"
import { Units } from "./units"
import { Builds } from "./builds"
import { deployer } from "@/lib/nodes"
import { ButtonLink } from "@/components/ui/button"
import { EmptyRow, Table, TableWrap } from "@/components/ui/table"
import { Facts } from "@/components/ui/facts"
import {
  Row,
  RowBody,
  RowMeta,
  Rows,
  RowTitle,
  RowTrail,
} from "@/components/ui/row"
import { Panel, Split, SplitAside, SplitMain } from "@/components/ui/split"

export const metadata: Metadata = { title: "App · Meridian" }

type AppDetail = components["schemas"]["AppDetail"]
type Instance = components["schemas"]["AccessoryInstance"]

// One line that answers "is this app running what Git says?"
function AppStatus({ app, cells }: { app: AppDetail; cells: BoardCell[] }) {
  if (cells.length === 0)
    return (
      <span className="text-ink-muted">Not assigned to any server yet.</span>
    )
  if (!app.version_path)
    return (
      <Badge>
        No version file yet, so Meridian can&apos;t compare versions.
      </Badge>
    )
  const release = app.release?.version
  const running = cells.filter(
    (c) =>
      release !== undefined &&
      c.versions.includes(release) &&
      c.versions.every((v) => v === release),
  ).length
  const quiet = cells.filter((c) => c.state === "stale").length
  const short = release ? shortVersion(release) : ""
  return (
    <>
      {running === cells.length ? (
        <Badge tone="ok" tooltip={release}>
          ✓ Running {short} everywhere
        </Badge>
      ) : (
        <Badge tone="warn" tooltip={release}>
          {running} of {pluralize(cells.length, "server")} run {short}
        </Badge>
      )}
      {quiet > 0 && (
        <>
          {" "}
          <Badge>{pluralize(quiet, "server")} silent</Badge>
        </>
      )}
    </>
  )
}

function InstanceState({ instance }: { instance: Instance }) {
  switch (instance.state) {
    case "running":
      return <Badge tone="ok">running</Badge>
    case "stopped":
      return <Badge tone="warn">stopped</Badge>
    case "missing":
      return <Badge tone="bad">not started</Badge>
    default:
      return (
        <Badge tooltip="No agent is reporting from this server">unknown</Badge>
      )
  }
}

export default async function AppPage({
  params,
}: {
  params: Promise<{ id: string }>
}) {
  const id = idParam((await params).id)
  const app = pageData(
    await (await api()).GET("/api/apps/{id}", { params: { path: { id } } }),
    `/apps/${id}`,
  )
  // A tunnel's edge config runs no app: its page is the tunnel.
  if (app.tunnel_anchor) redirect(`/tunnels#${app.tunnel_anchor}`)
  const servers = new Map(app.board.servers.map((s) => [s.id, s]))
  const boardApp = app.board.apps.find((a) => a.id === app.id)
  const group = app.board.groups[0]
  const cells = group
    ? group.columns
        .map((serverId) => group.cells.find((c) => c.server_id === serverId))
        .filter((c): c is BoardCell => Boolean(c))
    : []
  const destinationFlag = app.destination ? `-d ${app.destination}` : null
  const accessoryCommand = (verb: string, name: string) =>
    ["kaji accessory", verb, name, "-c", app.config_path, destinationFlag]
      .filter(Boolean)
      .join(" ")

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title={app.name}
        meta={
          <>
            <Badge>{app.kind}</Badge>{" "}
            <span>
              in{" "}
              <Link
                href={`/projects/${app.project.id}`}
                className="text-accent hover:underline"
              >
                {app.project.name}
              </Link>
            </span>
            {app.hostnames.map((host) => (
              <span key={host}>
                {" "}
                <a
                  href={`https://${host}`}
                  className="font-mono text-xs text-accent hover:underline"
                >
                  {host}
                </a>
              </span>
            ))}
          </>
        }
      >
        <ButtonLink
          href={`/apps/${app.id}/traffic`}
          prefetch={false}
          size="small"
        >
          <Icon name="traffic" />
          Traffic
        </ButtonLink>
        <ButtonLink href={`/apps/${app.id}/logs`} prefetch={false} size="small">
          <Icon name="logs" />
          Logs
        </ButtonLink>
      </PageHeader>
      <p data-app-status="">
        <AppStatus app={app} cells={cells} />
      </p>

      <Split>
        <SplitMain>
          <Units app={app} />

          <Builds app={app} />

          <TitledSection title="Servers" count={cells.length}>
            <TableWrap>
              <Table>
                <thead>
                  <tr>
                    <th scope="col">Running</th>
                    <th scope="col">Server</th>
                    <th scope="col">State</th>
                    <th scope="col">Roles</th>
                    <th scope="col">Health</th>
                    <th scope="col">Place</th>
                  </tr>
                </thead>
                <tbody>
                  {cells.map((cell) => {
                    const server = servers.get(cell.server_id)
                    return (
                      <tr key={cell.server_id}>
                        <td>
                          <VersionCell
                            cell={cell}
                            app={boardApp}
                            server={server}
                          />
                        </td>
                        <th scope="row">
                          <Link
                            href={`/servers/${cell.server_id}`}
                            className="font-mono text-xs"
                          >
                            {server?.name}
                          </Link>
                        </th>
                        <td>
                          <StateBadge state={cell.state} />
                        </td>
                        <td>{Object.keys(cell.role_states).join(", ")}</td>
                        <td>
                          {cell.health === "unhealthy" ? (
                            <Badge tone="bad">unhealthy</Badge>
                          ) : (
                            cell.health
                          )}
                        </td>
                        <td className="whitespace-nowrap">
                          {server && <Place server={server} />}
                        </td>
                      </tr>
                    )
                  })}
                  {cells.length === 0 && (
                    <EmptyRow columns={6}>Not assigned to any server.</EmptyRow>
                  )}
                </tbody>
              </Table>
            </TableWrap>
          </TitledSection>

          {app.accessories.length > 0 && (
            <TitledSection title="Accessories" count={app.accessories.length}>
              <p className="text-xs text-ink-muted">
                Run beside the app from the same config, such as databases and
                caches. Kaji starts them with <code>kaji accessory up</code>;{" "}
                <code>kaji deploy</code> leaves them alone.
              </p>
              <TableWrap>
                <Table>
                  <thead>
                    <tr>
                      <th scope="col">Accessory</th>
                      <th scope="col">Image</th>
                      <th scope="col">Server</th>
                      <th scope="col">State</th>
                    </tr>
                  </thead>
                  <tbody>
                    {app.accessories.flatMap((accessory) =>
                      accessory.instances.map((instance, i) => (
                        <tr key={`${accessory.name}-${instance.host}`}>
                          {i === 0 && (
                            <>
                              <th
                                scope="rowgroup"
                                rowSpan={accessory.instances.length}
                              >
                                <span className="font-mono">
                                  {accessory.name}
                                </span>
                              </th>
                              <td
                                rowSpan={accessory.instances.length}
                                className="font-mono text-xs"
                              >
                                {accessory.image || "–"}
                              </td>
                            </>
                          )}
                          <td className="whitespace-nowrap">
                            <span className="font-mono text-xs">
                              {instance.server_id ? (
                                <Link href={`/servers/${instance.server_id}`}>
                                  {instance.host}
                                </Link>
                              ) : (
                                instance.host
                              )}
                            </span>
                          </td>
                          <td>
                            <InstanceState instance={instance} />
                          </td>
                        </tr>
                      )),
                    )}
                  </tbody>
                </Table>
              </TableWrap>
              {app.accessories
                .filter((a) => a.instances.some((i) => i.state === "missing"))
                .map((a) => (
                  <div key={a.name} className="flex flex-col gap-3">
                    <p className="text-xs text-ink-muted">
                      Start <span className="font-mono">{a.name}</span> with
                    </p>
                    <CodeBlock
                      code={accessoryCommand("up", a.name)}
                      label="Terminal"
                    />
                  </div>
                ))}
            </TitledSection>
          )}

          <TitledSection title="Releases" count={app.releases.length}>
            {app.version_path && (
              <p className="text-xs text-ink-muted">
                From the Git history of <code>{app.version_path}</code>.
              </p>
            )}
            {app.releases.length > 0 ? (
              <Rows>
                {app.releases.map((release, i) => (
                  <Row key={release.commit_sha}>
                    <Avatar name={release.author ?? ""} small />
                    <RowBody>
                      <RowTitle>
                        <code className="font-semibold">
                          {shortVersion(release.version)}
                        </code>{" "}
                        {release.message}{" "}
                        {i === 0 && <Badge tone="accent">newest</Badge>}
                      </RowTitle>
                      <RowMeta>
                        {release.author} ·{" "}
                        <a href={release.url} className="font-mono">
                          {release.commit_sha.slice(0, 7)}
                        </a>
                      </RowMeta>
                    </RowBody>
                    <RowTrail>
                      <TimeAgo time={release.committed_at} />
                      {i === 0 &&
                        app.releases.length > 1 &&
                        app.version_path &&
                        app.kind !== "accessories" && (
                          <form
                            action={rollBack.bind(null, app.id, release.id)}
                            className="inline"
                          >
                            <ConfirmButton
                              variant="danger"
                              size="small"
                              message={`Revert ${release.commit_sha.slice(0, 7)} so the version file goes back to its previous value? ${deployer(app.deploy_mode).result}`}
                            >
                              Roll back
                            </ConfirmButton>
                          </form>
                        )}
                    </RowTrail>
                  </Row>
                ))}
              </Rows>
            ) : (
              <EmptyState title="No releases yet" icon="activity" />
            )}
          </TitledSection>

          <Disclosure summary="Configuration">
            <Facts>
              <dt>Config</dt>
              <dd>
                <a href={app.config_url} className="font-mono">
                  {app.config_path}
                </a>
                {destinationFlag && (
                  <>
                    {" "}
                    <code>{destinationFlag}</code>
                  </>
                )}
              </dd>
              <dt>Image</dt>
              <dd>
                <code>{app.image}</code>
              </dd>
              <dt>Roles</dt>
              <dd>
                {app.roles
                  .map((r) => `${r.name} (${pluralize(r.hosts, "host")})`)
                  .join(", ") || "–"}
              </dd>
              <dt>Version file</dt>
              <dd>
                {app.version_path ? (
                  <code>{app.version_path}</code>
                ) : (
                  <span className="text-ink-muted">
                    none yet: drift can&apos;t compare versions until one exists
                  </span>
                )}
              </dd>
              <dt>Source</dt>
              <dd>
                {app.source_repo || (
                  <span className="text-ink-muted">not set</span>
                )}
              </dd>
              <dt>Secrets</dt>
              <dd>{app.secret_names.join(", ") || "–"}</dd>
            </Facts>
          </Disclosure>
        </SplitMain>

        <SplitAside aria-label="Deploy">
          <Panel>
            {app.kind === "accessories" ? (
              <>
                <p className="text-ink-muted">
                  This config only runs accessories, so it is never deployed.
                  Start them with
                </p>
                <CodeBlock
                  code={app.accessories
                    .map((a) => accessoryCommand("up", a.name))
                    .join("\n")}
                  label="Terminal"
                />
              </>
            ) : (
              <DeployPanel app={app} />
            )}
          </Panel>
        </SplitAside>
      </Split>
    </div>
  )
}
