import Link from "next/link"
import { Icon, type IconName } from "@/components/icon"
import type { components } from "@/lib/api/schema"
import { LABELS, STATES } from "@/lib/drift"
import { pluralize, truncate } from "@/lib/text"
import { timeAgoInWords } from "@/lib/time"
import { avatarClass } from "@/components/avatar"
import { badgeClass } from "@/components/ui/badge"
import { ButtonLink } from "@/components/ui/button"
import {
  Row,
  RowBody,
  RowMeta,
  Rows,
  RowTitle,
  RowTrail,
} from "@/components/ui/row"
import { TableWrap } from "@/components/ui/table"
import { cellState, ink, stateTone } from "@/components/ui/tone"
import { cx } from "@/lib/cx"
import { Section, SectionHeader, SectionTitle } from "@/components/page"

export type Board = components["schemas"]["Board"]
export type BoardApp = components["schemas"]["BoardApp"]
export type BoardServer = components["schemas"]["BoardServer"]
export type BoardCell = components["schemas"]["BoardCell"]
export type BoardGroup = components["schemas"]["BoardGroup"]
export type AttentionItem = components["schemas"]["AttentionItem"]
export type BoardProject = components["schemas"]["BoardProject"]

export function StateIcon({ state }: { state: string }) {
  return <Icon name={state as IconName} />
}

// A drift state as an icon and a word: never colour alone.
export function StateBadge({ state }: { state: string | null | undefined }) {
  if (!state) {
    return (
      <span className="text-ink-faint" data-tooltip="Nothing here">
        –
      </span>
    )
  }
  return (
    <span className={badgeClass(stateTone[state])}>
      <StateIcon state={state} />
      {LABELS[state]}
    </span>
  )
}

// A chip's look. A link that is not the current filter lights up on hover.
function chipClass(link: boolean, current?: boolean): string {
  return cx(
    "inline-flex h-7 max-w-full items-center gap-1.5 rounded-full border px-3 text-xs text-ink",
    current ? "border-accent bg-accent-soft" : "border-line bg-canvas",
    link && !current && "hover:bg-surface",
    "icons:size-3.5 icons:stroke-2",
  )
}

// A count with its meaning; with href, a filter you toggle.
export function Chip({
  label,
  count,
  state,
  href,
  current,
}: {
  label: string
  count?: number
  state?: string
  href?: string
  current?: boolean
}) {
  const body = (
    <>
      {state && (
        <span className={cx("contents", ink[stateTone[state] ?? "mute"])}>
          <StateIcon state={state} />
        </span>
      )}
      <span className="truncate">{label}</span>
      {count !== undefined && (
        <span className="font-mono text-ink-muted">{count}</span>
      )}
    </>
  )
  if (!href) return <span className={chipClass(false, false)}>{body}</span>
  return (
    <Link
      href={href}
      className={chipClass(true, current)}
      aria-current={current ? "true" : undefined}
    >
      {body}
    </Link>
  )
}

// One app on one server: the version it runs, tinted by its drift state.
export function VersionCell({
  cell,
  app,
  server,
}: {
  cell: BoardCell
  app?: BoardApp
  server?: BoardServer
}) {
  const running = cell.versions.join(", ")
  let text: React.ReactNode
  if (cell.state === "missing" || cell.state === "unknown") {
    text = <StateIcon state={cell.state} />
  } else if (cell.state === "drifted") {
    text = (
      <>
        <StateIcon state={cell.state} />
        <span className="overflow-hidden text-ellipsis">
          {(cell.versions[0] ?? "").slice(0, 10)}
        </span>
      </>
    )
  } else {
    text = (
      <span className="overflow-hidden text-ellipsis">
        {cell.version?.slice(0, 10) ?? "–"}
      </span>
    )
  }
  const title = `${app?.name ?? "App"} on ${server?.name ?? "server"}: ${LABELS[cell.state]}${running ? `, running ${running}` : ""}`
  return (
    <span
      className={cx(
        "inline-flex h-6 max-w-24 min-w-11 items-center justify-center gap-0.5 overflow-hidden rounded-sm border px-1.5 font-mono text-xs font-medium whitespace-nowrap icons:size-3 icons:stroke-2",
        cellState[cell.state] ?? cellState.unknown,
      )}
      data-cell=""
      data-state={cell.state}
      data-tooltip={title}
    >
      <span className="sr-only">{LABELS[cell.state]}: </span>
      {text}
    </span>
  )
}

export function Disclosure({
  summary,
  open,
  children,
}: {
  summary: string
  open?: boolean
  children: React.ReactNode
}) {
  return (
    <details className="group" open={open}>
      <summary className="inline-flex items-center gap-1 text-xs font-medium text-ink-muted select-none hover:text-ink">
        <Icon
          name="chevron"
          className="size-3.5 -rotate-90 transition-transform duration-150 group-open:rotate-0"
        />
        {summary}
      </summary>
      <div className="mt-3">{children}</div>
    </details>
  )
}

export function Pagination({
  label,
  previous,
  next,
  previousLabel = "Previous",
  nextLabel = "Next",
}: {
  label: string
  previous?: string
  next?: string
  previousLabel?: string
  nextLabel?: string
}) {
  if (!previous && !next) return null
  return (
    <nav className="flex items-center justify-between gap-3" aria-label="Pages">
      {previous ? (
        <ButtonLink href={previous} size="small">
          <Icon name="previous" />
          {previousLabel}
        </ButtonLink>
      ) : (
        <span />
      )}
      <span className="text-xs text-ink-muted">{label}</span>
      {next ? (
        <ButtonLink href={next} size="small">
          <span>{nextLabel}</span>
          <Icon name="next" />
        </ButtonLink>
      ) : (
        <span />
      )}
    </nav>
  )
}

function index<T extends { id: number }>(items: T[]): Map<number, T> {
  return new Map(items.map((item) => [item.id, item]))
}

function rolesIn(cell: BoardCell, state: string): string[] {
  return Object.entries(cell.role_states)
    .filter(([, s]) => s === state)
    .map(([role]) => role)
}

function cellFor(board: Board, item: AttentionItem): BoardCell | undefined {
  for (const group of board.groups) {
    const cell = group.cells.find(
      (c) => c.app_id === item.app_id && c.server_id === item.server_id,
    )
    if (cell) return cell
  }
  return undefined
}

// One thing that needs attention, as a plain sentence, what it means, and
// where to go next.
function AttentionRow({
  item,
  board,
  projects,
  now,
}: {
  item: AttentionItem
  board: Board
  projects: Map<number, BoardProject>
  now: Date
}) {
  const app = item.app_id ? index(board.apps).get(item.app_id) : undefined
  const server = item.server_id
    ? index(board.servers).get(item.server_id)
    : undefined
  const project = item.project_id ? projects.get(item.project_id) : undefined
  const cell = cellFor(board, item)
  const appName = app && <strong className="font-semibold">{app.name}</strong>
  const serverName = server && (
    <strong className="font-mono font-semibold" data-tooltip={server.name}>
      {server.short_name}
    </strong>
  )
  const roleStates = cell ? Object.values(cell.role_states) : []

  let sentence: React.ReactNode
  let detail: React.ReactNode
  switch (item.state) {
    case "unsynced": {
      const repo = (
        <strong className="font-mono font-semibold">
          {project?.repo_full_name}
        </strong>
      )
      const checked = project?.checked_at ? new Date(project.checked_at) : null
      if (project?.sync_error) {
        sentence = <>Meridian can&apos;t read {repo} from GitHub.</>
      } else if (checked) {
        sentence = (
          <>
            Meridian hasn&apos;t read {repo} from GitHub for{" "}
            {timeAgoInWords(checked, now)}.
          </>
        )
      } else {
        sentence = <>Meridian hasn&apos;t read {repo} from GitHub yet.</>
      }
      const read = checked
        ? `The board compares its apps with Git as of ${timeAgoInWords(checked, now)} ago.`
        : "Its apps reach the board once it does."
      detail = project?.sync_error
        ? `${read} ${truncate(project.sync_error, 160)}`
        : `Its sync job isn't finishing, and the Jobs page says why. ${read}`
      break
    }
    case "missing": {
      const roles = cell ? rolesIn(cell, "missing") : []
      sentence = roleStates.every((s) => s === "missing") ? (
        <>
          {appName} isn&apos;t running on {serverName}, but Git says it should.
        </>
      ) : (
        <>
          {appName}&apos;s <code>{roles.join(", ")}</code> role isn&apos;t
          running on {serverName}, but Git says it should.
        </>
      )
      detail = `${roles.length === 1 ? "Role" : "Roles"}: ${roles.join(", ")}. A deploy may have failed, or the container stopped.`
      break
    }
    case "drifted":
      sentence = (
        <>
          {appName} on {serverName} runs{" "}
          <code>{cell?.versions.join(", ")}</code>, not{" "}
          <code>{cell?.release}</code> from Git.
        </>
      )
      detail = "A deploy may still be rolling out, or it stopped part-way."
      break
    case "stray": {
      const roles = cell ? rolesIn(cell, "stray") : []
      sentence = roleStates.every((s) => s === "stray") ? (
        <>
          {appName} is running on {serverName}, but Git doesn&apos;t put it
          there.
        </>
      ) : (
        <>
          {appName} runs its{" "}
          <code>{roles.filter(Boolean).join(", ") || "unnamed"}</code> role on{" "}
          {serverName}, but Git doesn&apos;t put that role there.
        </>
      )
      detail = "Remove it, or add the server to the app's config."
      break
    }
    case "stale":
      if (server) {
        sentence = <>{serverName}&apos;s agent stopped reporting.</>
        detail = `Last heard from ${server.last_seen_at ? timeAgoInWords(new Date(server.last_seen_at), now) : "never"} ago. ${pluralize(item.count, "app")} can't be checked there until it's back.`
      } else {
        sentence = (
          <>
            <strong className="font-semibold">
              {pluralize(item.count, "agent")}
            </strong>{" "}
            stopped reporting.
          </>
        )
        detail =
          "Their servers can't be checked until they report again. The Agents page lists them."
      }
      break
  }

  let action: React.ReactNode
  if (project?.sync_error) {
    action = (
      <ButtonLink href={`/projects/${project.id}`} size="small">
        Open project
      </ButtonLink>
    )
  } else if (project) {
    action = (
      <ButtonLink href="/jobs" size="small">
        See jobs
      </ButtonLink>
    )
  } else if (app) {
    action = (
      <ButtonLink href={`/apps/${app.id}`} size="small">
        Open {app.service}
      </ButtonLink>
    )
  } else if (server) {
    action = (
      <ButtonLink href={`/servers/${server.id}`} size="small">
        Open server
      </ButtonLink>
    )
  } else {
    action = (
      <ButtonLink href="/agents" size="small">
        See agents
      </ButtonLink>
    )
  }

  return (
    <Row>
      <span
        className={avatarClass(stateTone[item.state] ?? "mute")}
        aria-hidden="true"
      >
        <StateIcon state={item.state} />
      </span>
      <RowBody>
        <RowTitle>{sentence}</RowTitle>
        <RowMeta>{detail}</RowMeta>
      </RowBody>
      <RowTrail>{action}</RowTrail>
    </Row>
  )
}

export function Attention({
  board,
  projects,
}: {
  board: Board
  projects: BoardProject[]
}) {
  const items = board.attention
  if (items.length === 0) return null
  const now = new Date()
  const byId = index(projects)
  const shown = 4
  const more = items.length - shown
  const rows = (list: AttentionItem[], offset: number) =>
    list.map((item, i) => (
      <AttentionRow
        key={offset + i}
        item={item}
        board={board}
        projects={byId}
        now={now}
      />
    ))
  return (
    <Section aria-labelledby="attention">
      <SectionHeader>
        <SectionTitle id="attention" count={items.length}>
          Needs attention
        </SectionTitle>
      </SectionHeader>
      <Rows>{rows(items.slice(0, shown), 0)}</Rows>
      {more > 0 && (
        <Disclosure
          summary={`${pluralize(more, "more thing")} ${more === 1 ? "needs" : "need"} attention`}
        >
          <Rows>{rows(items.slice(shown), shown)}</Rows>
        </Disclosure>
      )}
    </Section>
  )
}

function serverLabel(server: BoardServer, grouped: boolean): string {
  const parts = server.short_name.split("-")
  return grouped && parts.length > 2
    ? parts
        .slice(1)
        .filter((p) => p !== "node")
        .join("-")
    : server.short_name
}

function groupTitle(board: Board, group: BoardGroup): string {
  if (group.name) return group.name
  return board.group_by ? `No ${board.group_by}` : "All servers"
}

// The matrix's cells. Each cell carries its own classes: the head row's
// cells have no rule above them, and the name column stays put while the
// grid scrolls sideways (sticky, on the canvas, lit with its row).
const rule = "border-t border-line"
const cell = "px-1 py-1.5 text-center"
const regionStart = "border-s border-line"
const head =
  "px-3 py-2 text-start text-xs font-semibold tracking-wider text-ink-muted uppercase"
const sticky = "sticky start-0 z-1 max-w-56 bg-canvas px-3 text-start"
const name = cx(sticky, "font-normal group-hover:bg-surface")
const nameLink = "block truncate font-medium text-ink hover:text-accent"
const serverLink =
  "inline-block max-w-24 overflow-hidden text-ellipsis align-bottom font-mono text-xs font-normal text-ink-muted hover:text-accent"
const row = "group hover:bg-surface"

// The board as one table. Apps × servers puts each group's servers under a
// shared heading; servers × apps groups the rows instead.
export function Matrix({ board }: { board: Board }) {
  const apps = index(board.apps)
  const servers = index(board.servers)
  const grouped = Boolean(board.group_by)
  const cellAt = (group: BoardGroup, appId: number, serverId: number) =>
    group.cells.find((c) => c.app_id === appId && c.server_id === serverId)

  if (board.view === "apps") {
    const rows = [...new Set(board.groups.flatMap((g) => g.rows))]
    return (
      <TableWrap>
        <table className="text-sm" data-board-grid="">
          <thead>
            {(grouped || board.groups.length > 1) && (
              <tr>
                <td className={sticky} colSpan={2}></td>
                {board.groups.map((group) => (
                  <th
                    key={group.name}
                    scope="colgroup"
                    colSpan={group.columns.length}
                    className={cx(
                      regionStart,
                      "px-2 pt-2 text-start text-xs font-semibold whitespace-nowrap",
                    )}
                  >
                    {groupTitle(board, group)}
                  </th>
                ))}
              </tr>
            )}
            <tr>
              <th scope="col" className={cx(sticky, head)}>
                App
              </th>
              <th scope="col" className={head}>
                Git
              </th>
              {board.groups.map((group) =>
                group.columns.map((id, i) => {
                  const server = servers.get(id)
                  if (!server) return null
                  return (
                    <th
                      key={`${group.name}-${id}`}
                      scope="col"
                      className={cx(cell, i === 0 && regionStart)}
                    >
                      <Link
                        href={`/servers/${id}`}
                        className={serverLink}
                        data-tooltip={server.name}
                      >
                        {serverLabel(server, grouped)}
                      </Link>
                    </th>
                  )
                }),
              )}
            </tr>
          </thead>
          <tbody>
            {rows.map((appId) => {
              const app = apps.get(appId)
              if (!app) return null
              return (
                <tr key={appId} className={row}>
                  <th scope="row" className={cx(name, rule, "py-1.5")}>
                    <Link href={`/apps/${appId}`} className={nameLink}>
                      {app.name}
                    </Link>
                  </th>
                  <td
                    className={cx(
                      rule,
                      "px-2 py-1.5 text-start font-mono text-xs whitespace-nowrap text-ink-muted",
                    )}
                  >
                    {app.release && app.release_url ? (
                      <a
                        href={app.release_url}
                        target="_blank"
                        rel="noopener"
                        data-tooltip={app.release}
                      >
                        {app.release.slice(0, 12)}
                      </a>
                    ) : (
                      "–"
                    )}
                  </td>
                  {board.groups.map((group) =>
                    group.columns.map((serverId, i) => {
                      const found = cellAt(group, appId, serverId)
                      return (
                        <td
                          key={`${group.name}-${serverId}`}
                          className={cx(rule, cell, i === 0 && regionStart)}
                        >
                          {found && (
                            <VersionCell
                              cell={found}
                              app={app}
                              server={servers.get(serverId)}
                            />
                          )}
                        </td>
                      )
                    }),
                  )}
                </tr>
              )
            })}
          </tbody>
        </table>
      </TableWrap>
    )
  }

  const columns = [...new Set(board.groups.flatMap((g) => g.columns))]
    .map((id) => apps.get(id))
    .filter((a): a is BoardApp => Boolean(a))
    .sort((a, b) => a.name.localeCompare(b.name))
  return (
    <TableWrap>
      <table className="text-sm" data-board-grid="">
        <thead>
          <tr>
            <th scope="col" className={cx(sticky, head)}>
              Server
            </th>
            {columns.map((app) => (
              <th key={app.id} scope="col" className={cell}>
                <Link
                  href={`/apps/${app.id}`}
                  className={serverLink}
                  data-tooltip={app.name}
                >
                  {app.name}
                </Link>
              </th>
            ))}
          </tr>
        </thead>
        {board.groups.map((group) => (
          <tbody key={group.name}>
            {grouped && (
              <tr>
                <th
                  scope="rowgroup"
                  colSpan={columns.length + 1}
                  className={cx(
                    rule,
                    "bg-surface px-3 py-1.5 text-start text-xs font-semibold",
                  )}
                >
                  {groupTitle(board, group)}
                </th>
              </tr>
            )}
            {group.rows.map((serverId) => {
              const server = servers.get(serverId)
              if (!server) return null
              return (
                <tr key={serverId} className={row}>
                  <th scope="row" className={cx(name, rule, "py-1.5")}>
                    <Link
                      href={`/servers/${serverId}`}
                      className="block truncate font-mono text-xs text-ink hover:text-accent"
                      data-tooltip={server.name}
                    >
                      {serverLabel(server, false)}
                    </Link>
                  </th>
                  {columns.map((app) => {
                    const found = cellAt(group, app.id, serverId)
                    return (
                      <td key={app.id} className={cx(rule, cell)}>
                        {found && (
                          <VersionCell cell={found} app={app} server={server} />
                        )}
                      </td>
                    )
                  })}
                </tr>
              )
            })}
          </tbody>
        ))}
      </table>
    </TableWrap>
  )
}

// The state chips: All, then every state with cells, each a filter.
export function StateChips({
  board,
  href,
}: {
  board: Board
  href: (state: string | undefined) => string
}) {
  const total = Object.values(board.summary).reduce((a, b) => a + b, 0)
  return (
    <div
      className="flex flex-wrap items-center gap-1.5"
      data-summary=""
      role="group"
      aria-label="Filter by state"
    >
      <Chip
        label="All"
        count={total}
        current={!board.state}
        href={href(undefined)}
      />
      {STATES.map((state) => {
        const count = board.summary[state] ?? 0
        if (count === 0 && board.state !== state) return null
        return (
          <Chip
            key={state}
            label={LABELS[state] ?? state}
            count={count}
            state={state}
            current={board.state === state}
            href={href(board.state === state ? undefined : state)}
          />
        )
      })}
    </div>
  )
}
