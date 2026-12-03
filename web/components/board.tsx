import Link from "next/link";
import { formatValue } from "@/components/charts/format";
import { Meter } from "@/components/charts/meter";
import { Sparkline } from "@/components/charts/sparkline";
import { Icon, type IconName } from "@/components/icon";
import { badgeClass } from "@/components/ui/badge";
import { ButtonLink } from "@/components/ui/button";
import { stateTone, type Tone } from "@/components/ui/tone";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { LABELS, MEANINGS, STATES } from "@/lib/drift";
import { pluralize } from "@/lib/text";

type Board = components["schemas"]["Board"];
type BoardApp = components["schemas"]["BoardApp"];
type BoardServer = components["schemas"]["BoardServer"];
type BoardCell = components["schemas"]["BoardCell"];
type BoardGroup = components["schemas"]["BoardGroup"];
type AttentionItem = components["schemas"]["AttentionItem"];

export const StateIcon = ({ state }: { state: string }) => {
  return <Icon name={state as IconName} />;
};

// A drift state as an icon and a word: never colour alone.
export const StateBadge = ({ state }: { state: string | null | undefined }) => {
  if (!state) {
    return (
      <span className="text-ink-faint" data-tooltip="Nothing here">
        –
      </span>
    );
  }
  return (
    <span className={badgeClass(stateTone[state])}>
      <StateIcon state={state} />
      {LABELS[state]}
    </span>
  );
};

// A state's dot: a small round tint beside a name or in a chip.
const dotTone: Record<Tone, string> = {
  ok: "bg-ok",
  warn: "bg-warn",
  bad: "bg-bad",
  info: "bg-info",
  mute: "bg-mute",
  accent: "bg-accent"
};

const Dot = ({ tone }: { tone: Tone }) => {
  return (
    <span
      className={cx("inline-block size-2 shrink-0 rounded-full", dotTone[tone])}
      aria-hidden="true"
    />
  );
};

// A chip's look. A link that is not the current filter lights up on hover.
const chipClass = (link: boolean, current?: boolean): string => {
  return cx(
    "inline-flex h-7 max-w-full items-center gap-1.5 rounded-full border px-2.5 text-control",
    current
      ? "border-accent/40 bg-accent-soft text-accent-strong"
      : "border-line bg-canvas text-ink-muted",
    link && !current && "hover:bg-surface hover:text-ink"
  );
};

// A count with its meaning; with href, a filter you toggle.
export const Chip = ({
  label,
  count,
  state,
  href,
  current
}: {
  label: string;
  count?: number;
  state?: string;
  href?: string;
  current?: boolean;
}) => {
  const body = (
    <>
      {state && <Dot tone={stateTone[state] ?? "mute"} />}
      <span className="truncate">{label}</span>
      {count !== undefined && <b className="font-semibold text-ink">{count}</b>}
    </>
  );
  if (!href) return <span className={chipClass(false, false)}>{body}</span>;
  return (
    <Link
      href={href}
      className={chipClass(true, current)}
      aria-current={current ? "true" : undefined}
    >
      {body}
    </Link>
  );
};

// A version cell's look: the state's tint, and a border that differs per
// state, so colour is never the only cue: solid in sync, thick drifted,
// dashed missing, dotted stray, grey and dashed when stale or unknown.
const cellLook: Record<string, string> = {
  in_sync: "border border-ok-line bg-ok-soft text-ok",
  drifted: "border-2 border-warn-line bg-warn-soft text-warn",
  missing: "border border-dashed border-bad-line bg-bad-soft text-bad",
  stray: "border border-dotted border-info-line bg-info-soft text-info",
  stale: "border border-dashed border-line bg-mute-soft text-mute",
  unknown: "border border-dashed border-line bg-mute-soft text-mute"
};

const cellClass = (state: string, fit = true) =>
  cx(
    fit && "max-w-24",
    "inline-flex h-5.5 items-center gap-1 overflow-hidden rounded-sm px-1.5 font-mono text-2xs whitespace-nowrap icons:size-3 icons:shrink-0 icons:stroke-2",
    cellLook[state] ?? cellLook.unknown
  );

// One app on one server: an icon and the version it runs, or what is wrong.
export const VersionCell = ({
  cell,
  app,
  server
}: {
  cell: BoardCell;
  app?: BoardApp;
  server?: BoardServer;
}) => {
  const running = cell.versions.join(", ");
  const text =
    cell.state === "in_sync"
      ? (cell.version ?? "–")
      : cell.state === "drifted"
        ? (cell.versions[0] ?? "")
        : (LABELS[cell.state] ?? cell.state).toLowerCase();
  const title = `${app?.name ?? "App"} on ${server?.name ?? "server"}: ${(LABELS[cell.state] ?? cell.state).toLowerCase()}${running ? `, runs ${running}` : ""}${cell.state === "drifted" && cell.release ? `, should run ${cell.release}` : ""}`;
  return (
    <span className={cellClass(cell.state)} data-cell="" data-tooltip={title}>
      <span className="sr-only">{LABELS[cell.state]}: </span>
      <StateIcon state={cell.state} />
      <span className="overflow-hidden text-ellipsis">{text.slice(0, 12)}</span>
    </span>
  );
};

// The key under the board: each state's cell look, with what it means on
// hover.
export const CellKey = () => {
  const shown = ["in_sync", "drifted", "missing", "stray", "stale"];
  const words: Record<string, string> = {
    in_sync: "solid · in sync",
    drifted: "thick · drifted",
    missing: "dashed · missing",
    stray: "dotted · stray",
    stale: "grey · stale"
  };
  return (
    <div className="flex flex-wrap items-center gap-4 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
      <span>
        Cells show the version each server runs. Border style repeats the
        colour:
      </span>
      {shown.map((state) => (
        <span
          key={state}
          className={cellClass(state, false)}
          data-tooltip={MEANINGS[state]}
        >
          {words[state]}
        </span>
      ))}
    </div>
  );
};

export const Disclosure = ({
  summary,
  open,
  children
}: {
  summary: string;
  open?: boolean;
  children: React.ReactNode;
}) => {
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
  );
};

export const Pagination = ({
  label,
  previous,
  next,
  previousLabel = "Previous",
  nextLabel = "Next"
}: {
  label: string;
  previous?: string;
  next?: string;
  previousLabel?: string;
  nextLabel?: string;
}) => {
  if (!previous && !next) return null;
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
  );
};

const index = <T extends { id: number }>(items: T[]): Map<number, T> => {
  return new Map(items.map((item) => [item.id, item]));
};

const rolesIn = (cell: BoardCell, state: string): string[] => {
  return Object.entries(cell.role_states)
    .filter(([, s]) => s === state)
    .map(([role]) => role);
};

const cellFor = (board: Board, item: AttentionItem): BoardCell | undefined => {
  for (const group of board.groups) {
    const cell = group.cells.find(
      (c) => c.app_id === item.app_id && c.server_id === item.server_id
    );
    if (cell) return cell;
  }
  return undefined;
};

const two = (n: number) => String(n).padStart(2, "0");
const clock = (t: Date) => `${two(t.getUTCHours())}:${two(t.getUTCMinutes())}`;

// How long, roughly: "40 min", "3 h", "2 days".
const silentFor = (from: Date, now: Date): string => {
  const s = Math.max(Math.round((now.getTime() - from.getTime()) / 1000), 0);
  if (s < 3600) return `${Math.max(Math.floor(s / 60), 1)} min`;
  if (s < 86400) return `${Math.floor(s / 3600)} h`;
  const d = Math.floor(s / 86400);
  return d === 1 ? "1 day" : `${d} days`;
};

// A failed deployment that is still its service's newest, for the
// attention list.
type FailedDeploy = {
  id: number;
  service: { id: number; name: string };
  error: string | null;
  serving?: number;
};

// One thing that needs attention: what kind, a plain sentence, what it
// means, and where to go next.
const AttentionRow = ({
  tone,
  icon,
  word,
  sentence,
  detail,
  action
}: {
  tone: Tone;
  icon: IconName;
  word: string;
  sentence: React.ReactNode;
  detail: React.ReactNode;
  action: React.ReactNode;
}) => {
  return (
    <li className="flex min-w-0 items-center gap-3 border-b border-line px-4 py-3 last:border-b-0">
      <span className={cx(badgeClass(tone), "w-19 shrink-0")}>
        <Icon name={icon} />
        {word}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="wrap-anywhere">{sentence}</span>
        <span className="text-xs wrap-anywhere text-ink-muted">{detail}</span>
      </div>
      <div className="shrink-0">{action}</div>
    </li>
  );
};

const link = "text-accent hover:underline";

const DriftRow = ({
  item,
  board,
  now
}: {
  item: AttentionItem;
  board: Board;
  now: Date;
}) => {
  const app = item.app_id ? index(board.apps).get(item.app_id) : undefined;
  const server = item.server_id
    ? index(board.servers).get(item.server_id)
    : undefined;
  const cell = cellFor(board, item);
  const appName = app && (
    <Link href={`/services/${app.id}`} className={link}>
      {app.name}
    </Link>
  );
  const serverName = server && (
    <Link
      href={`/servers/${server.id}`}
      className={cx(link, "font-mono text-xs")}
      data-tooltip={server.name}
    >
      {server.short_name}
    </Link>
  );
  const roleStates = cell ? Object.values(cell.role_states) : [];
  const openService = app && (
    <ButtonLink href={`/services/${app.id}`} size="small">
      Open service
    </ButtonLink>
  );

  switch (item.state) {
    case "missing": {
      const roles = cell ? rolesIn(cell, "missing") : [];
      return (
        <AttentionRow
          tone="bad"
          icon="missing"
          word="Missing"
          sentence={
            roleStates.every((s) => s === "missing") ? (
              <>
                {appName} is missing on {serverName}
              </>
            ) : (
              <>
                {appName}&apos;s <code>{roles.join(", ")}</code> role is missing
                on {serverName}
              </>
            )
          }
          detail="Meridian places it there, but nothing is running. A deploy may have failed, or the container stopped."
          action={openService}
        />
      );
    }
    case "drifted":
      return (
        <AttentionRow
          tone="warn"
          icon="drifted"
          word="Drifted"
          sentence={
            <>
              {appName} is drifted on {serverName}
            </>
          }
          detail={
            <>
              Runs <code>{cell?.versions.join(", ")}</code>
              {cell?.release && (
                <>
                  , should run <code>{cell.release}</code>
                </>
              )}
              . A deploy may still be rolling out, or it stopped part-way.
            </>
          }
          action={openService}
        />
      );
    case "stray": {
      const roles = cell ? rolesIn(cell, "stray") : [];
      return (
        <AttentionRow
          tone="info"
          icon="stray"
          word="Stray"
          sentence={
            roleStates.every((s) => s === "stray") ? (
              <>
                {appName} is running on {serverName}, but Meridian doesn&apos;t
                place it there
              </>
            ) : (
              <>
                {appName} runs its{" "}
                <code>{roles.filter(Boolean).join(", ") || "unnamed"}</code>{" "}
                role on {serverName}, but Meridian doesn&apos;t place that role
                there
              </>
            )
          }
          detail="Left over from before a move, or started by hand."
          action={
            server && (
              <ButtonLink href={`/servers/${server.id}`} size="small">
                Inspect on {server.short_name}
              </ButtonLink>
            )
          }
        />
      );
    }
    default: {
      const seen = server?.last_seen_at ? new Date(server.last_seen_at) : null;
      return (
        <AttentionRow
          tone="warn"
          icon="stale"
          word="Silent"
          sentence={
            server ? (
              seen ? (
                <>
                  {serverName} has been silent for {silentFor(seen, now)}
                </>
              ) : (
                <>{serverName}&apos;s agent stopped reporting</>
              )
            ) : (
              <>{pluralize(item.count, "agent")} stopped reporting</>
            )
          }
          detail={
            server
              ? `${seen ? `Last report at ${clock(seen)}. ` : ""}${pluralize(item.count, "app")} can't be checked there until it's back.`
              : "Their servers can't be checked until they report again. The Agents page lists them."
          }
          action={
            <ButtonLink href="/agents" size="small">
              Check agent
            </ButtonLink>
          }
        />
      );
    }
  }
};

// What needs attention: the board's drift, then deploys that failed and are
// still their service's newest.
export const Attention = ({
  board,
  failed = []
}: {
  board: Board;
  failed?: FailedDeploy[];
}) => {
  const total = board.attention.length + failed.length;
  if (total === 0) return null;
  const now = new Date();
  return (
    <section
      className="min-w-0 rounded-tile border border-line bg-canvas"
      aria-labelledby="attention"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
        <h2 id="attention" className="text-sm font-medium">
          Needs attention
        </h2>
        <span className="text-xs text-ink-muted">
          {pluralize(total, "item")}
        </span>
      </div>
      <ul>
        {board.attention.map((item) => (
          <DriftRow
            key={`${item.state}-${item.app_id}-${item.server_id}`}
            item={item}
            board={board}
            now={now}
          />
        ))}
        {failed.map((d) => (
          <AttentionRow
            key={`failed-${d.id}`}
            tone="bad"
            icon="bad"
            word="Failed"
            sentence={
              <>
                <Link href={`/services/${d.service.id}`} className={link}>
                  {d.service.name}
                </Link>{" "}
                deploy{" "}
                <Link href={`/deployments/${d.id}`} className={link}>
                  #{d.id}
                </Link>{" "}
                failed
              </>
            }
            detail={[
              d.error,
              d.serving ? `#${d.serving} is still serving.` : null
            ]
              .filter(Boolean)
              .join(d.error?.match(/[.!?]$/) ? " " : ". ")}
            action={
              <ButtonLink href={`/deployments/${d.id}`} size="small">
                Open build log
              </ButtonLink>
            }
          />
        ))}
      </ul>
    </section>
  );
};

const serverLabel = (server: BoardServer, grouped: boolean): string => {
  const parts = server.short_name.split("-");
  return grouped && parts.length > 2
    ? parts
        .slice(1)
        .filter((p) => p !== "node")
        .join("-")
    : server.short_name;
};

const groupTitle = (board: Board, group: BoardGroup): string => {
  if (group.name) return group.name;
  return board.group_by ? `No ${board.group_by}` : "All servers";
};

// The worst state among cells, as a dot's tone: missing, drifted, stray,
// then stale; ok when every cell is in sync.
const worst = (cells: (BoardCell | undefined)[]): Tone | null => {
  const found = ["missing", "drifted", "stray", "stale"].find((s) =>
    cells.some((c) => c?.state === s)
  );
  if (found) return stateTone[found] ?? "mute";
  return cells.some((c) => c?.state === "in_sync") ? "ok" : null;
};

// Each server's CPU share now (null: none in the last few steps), and
// whether every reporting server is in the map.
export type ServerCpu = {
  byServer: Map<number, number | null>;
  complete: boolean;
};

// Each service's requests over the last day: the sparkline's points and the
// rate. complete says every service with traffic is in byApp, so one that
// isn't served no HTTP.
export type AppRequests = {
  byApp: Map<
    number,
    { points: readonly (readonly (number | null)[])[]; rate: number | null }
  >;
  complete: boolean;
};

// The matrix's cells. The name column stays put while the grid scrolls
// sideways.
const rule = "border-b border-line";
const label =
  "text-2xs font-medium tracking-wider whitespace-nowrap text-ink-muted uppercase";
const headCell = cx(label, "px-2 py-2 text-start");
const cell = "px-2 py-1.5 text-start";
const groupStart = "border-s border-line";
const sticky = "sticky start-0 z-1 bg-canvas ps-4 pe-2 text-start";
const row = "group hover:bg-surface";
const name = cx(sticky, "py-1.5 font-normal group-hover:bg-surface");

const Empty = () => {
  return (
    <span className="text-ink-faint" role="img" aria-label="Not placed here">
      ·
    </span>
  );
};

// The board as one table. Apps × servers puts each group's servers under a
// shared heading; servers × apps groups the rows, and its app columns sit
// under their project. Cells that don't match the state filter fade.
export const Matrix = ({
  board,
  requests,
  cpu
}: {
  board: Board;
  // Each app's requests, or null to leave the column out.
  requests?: AppRequests | null;
  // Each server's CPU share now, or null to leave the column out.
  cpu?: ServerCpu | null;
}) => {
  const apps = index(board.apps);
  const servers = index(board.servers);
  const grouped = Boolean(board.group_by);
  const cellAt = (group: BoardGroup, appId: number, serverId: number) =>
    group.cells.find((c) => c.app_id === appId && c.server_id === serverId);
  const faded = (found: BoardCell | undefined) =>
    board.state && found?.state !== board.state ? "opacity-35" : undefined;
  const now = new Date();

  if (board.view === "apps") {
    const rows = [...new Set(board.groups.flatMap((g) => g.rows))];
    const left = requests ? 4 : 3;
    return (
      <div className="relative overflow-x-auto">
        <table className="w-full min-w-240 text-sm" data-board-grid="">
          <thead className="bg-surface">
            {(grouped || board.groups.length > 1) && (
              <tr className={rule}>
                <th
                  scope="col"
                  colSpan={left}
                  className={cx(sticky, "bg-surface py-1.5", label)}
                >
                  {board.group_by
                    ? board.group_by.charAt(0).toUpperCase() +
                      board.group_by.slice(1)
                    : "Servers"}
                </th>
                {board.groups.map((group) => (
                  <th
                    key={group.name}
                    scope="colgroup"
                    colSpan={group.columns.length}
                    className={cx(groupStart, "px-2 py-1.5 text-start", label)}
                  >
                    {groupTitle(board, group)}
                  </th>
                ))}
              </tr>
            )}
            <tr className={rule}>
              <th scope="col" className={cx(sticky, "bg-surface py-2", label)}>
                App
              </th>
              <th scope="col" className={headCell}>
                Project
              </th>
              <th scope="col" className={headCell}>
                Deployed
              </th>
              {requests && (
                <th scope="col" className={headCell}>
                  Req, 24h
                </th>
              )}
              {board.groups.map((group) =>
                group.columns.map((id, i) => {
                  const server = servers.get(id);
                  if (!server) return null;
                  const seen = server.last_seen_at
                    ? new Date(server.last_seen_at)
                    : null;
                  const sub = server.stale
                    ? `silent ${seen ? silentFor(seen, now) : ""}`.trim()
                    : server.labels.role;
                  return (
                    <th
                      key={`${group.name}-${id}`}
                      scope="col"
                      className={cx(
                        "px-2 py-2 text-start align-top font-normal",
                        i === 0 && groupStart
                      )}
                    >
                      <Link
                        href={`/servers/${id}`}
                        className="block max-w-28 truncate font-mono text-xs font-semibold text-ink hover:text-accent"
                        data-tooltip={server.name}
                      >
                        {serverLabel(server, grouped)}
                      </Link>
                      {sub && (
                        <span className="block text-2xs text-ink-muted">
                          {sub}
                        </span>
                      )}
                    </th>
                  );
                })
              )}
            </tr>
          </thead>
          <tbody>
            {rows.map((appId) => {
              const app = apps.get(appId);
              if (!app) return null;
              const cells = board.groups.flatMap((g) =>
                g.columns.map((s) => cellAt(g, appId, s))
              );
              const dot = worst(cells);
              const req = requests?.byApp.get(appId);
              return (
                <tr key={appId} className={cx(row, rule)}>
                  <th scope="row" className={name}>
                    <span className="flex min-w-0 items-center gap-2">
                      {dot ? (
                        <Dot tone={dot} />
                      ) : (
                        <span className="size-2 shrink-0" />
                      )}
                      <Link
                        href={`/services/${appId}`}
                        className="truncate font-medium text-ink hover:text-accent"
                      >
                        {app.name}
                      </Link>
                    </span>
                  </th>
                  <td
                    className={cx(
                      cell,
                      "text-xs whitespace-nowrap text-ink-muted"
                    )}
                  >
                    {app.project_name}
                  </td>
                  <td
                    className={cx(
                      cell,
                      "max-w-26 truncate font-mono text-xs text-ink-muted"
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
                      <span data-tooltip={app.release ?? undefined}>
                        {app.release?.slice(0, 12) ?? "–"}
                      </span>
                    )}
                  </td>
                  {requests && (
                    <td className={cell}>
                      {req ? (
                        <span className="flex items-center gap-1.5">
                          <Sparkline
                            points={req.points}
                            className="block h-4 w-11"
                          />
                          <span className="text-xs whitespace-nowrap text-ink-muted">
                            {formatValue(req.rate, "per_min")}
                          </span>
                        </span>
                      ) : (
                        <span className="text-xs whitespace-nowrap text-ink-muted">
                          {requests.complete ? "no HTTP" : "–"}
                        </span>
                      )}
                    </td>
                  )}
                  {board.groups.map((group) =>
                    group.columns.map((serverId, i) => {
                      const found = cellAt(group, appId, serverId);
                      return (
                        <td
                          key={`${group.name}-${serverId}`}
                          className={cx(cell, i === 0 && groupStart)}
                        >
                          <span className={cx("block", faded(found))}>
                            {found ? (
                              <VersionCell
                                cell={found}
                                app={app}
                                server={servers.get(serverId)}
                              />
                            ) : (
                              <Empty />
                            )}
                          </span>
                        </td>
                      );
                    })
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    );
  }

  const columns = [...new Set(board.groups.flatMap((g) => g.columns))]
    .map((id) => apps.get(id))
    .filter((a): a is BoardApp => Boolean(a))
    .sort(
      (a, b) =>
        a.project_name.localeCompare(b.project_name) ||
        a.name.localeCompare(b.name)
    );
  const projects: { name: string; span: number }[] = [];
  for (const app of columns) {
    const prev = projects[projects.length - 1];
    if (prev && prev.name === app.project_name) prev.span += 1;
    else projects.push({ name: app.project_name, span: 1 });
  }
  const startsProject = (i: number) =>
    i === 0 || columns[i - 1]?.project_name !== columns[i]?.project_name;
  const left = cpu ? 3 : 2;
  return (
    <div className="relative overflow-x-auto">
      <table className="w-full min-w-240 text-sm" data-board-grid="">
        <thead className="bg-surface">
          <tr className={rule}>
            <th
              scope="col"
              colSpan={left}
              className={cx(sticky, "bg-surface py-1.5", label)}
            >
              Project
            </th>
            {projects.map((p) => (
              <th
                key={p.name}
                scope="colgroup"
                colSpan={p.span}
                className={cx(groupStart, "px-2 py-1.5 text-start", label)}
              >
                {p.name}
              </th>
            ))}
          </tr>
          <tr className={rule}>
            <th scope="col" className={cx(sticky, "bg-surface py-2", label)}>
              Server
            </th>
            <th scope="col" className={headCell}>
              Place
            </th>
            {cpu && (
              <th scope="col" className={headCell}>
                CPU
              </th>
            )}
            {columns.map((app, i) => (
              <th
                key={app.id}
                scope="col"
                className={cx(
                  "px-2 py-2 text-start",
                  startsProject(i) && groupStart
                )}
              >
                <Link
                  href={`/services/${app.id}`}
                  className="block max-w-24 font-mono text-xs font-semibold wrap-anywhere text-ink hover:text-accent"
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
              <tr className={rule}>
                <th
                  scope="rowgroup"
                  colSpan={columns.length + left}
                  className={cx(
                    sticky,
                    "bg-surface py-1.5 text-xs font-semibold"
                  )}
                >
                  {groupTitle(board, group)}
                </th>
              </tr>
            )}
            {group.rows.map((serverId) => {
              const server = servers.get(serverId);
              if (!server) return null;
              const cells = columns.map((app) =>
                cellAt(group, app.id, serverId)
              );
              const dot: Tone = server.stale ? "warn" : (worst(cells) ?? "ok");
              const share = cpu?.byServer.get(serverId) ?? null;
              // A server past a truncated list may well be reporting.
              const unknown =
                cpu != null && !cpu.complete && !cpu.byServer.has(serverId);
              const place = [server.labels.provider, server.labels.region]
                .filter(Boolean)
                .join(" · ");
              return (
                <tr key={serverId} className={cx(row, rule)}>
                  <th scope="row" className={name}>
                    <span className="flex min-w-0 items-center gap-2">
                      <Dot tone={dot} />
                      <Link
                        href={`/servers/${serverId}`}
                        className="truncate font-mono text-xs font-semibold text-ink hover:text-accent"
                        data-tooltip={server.name}
                      >
                        {serverLabel(server, false)}
                      </Link>
                    </span>
                  </th>
                  <td
                    className={cx(
                      cell,
                      "text-xs whitespace-nowrap text-ink-muted"
                    )}
                  >
                    {place || "–"}
                  </td>
                  {cpu && (
                    <td className={cx(cell, "w-20")}>
                      <span className="flex flex-col gap-1">
                        <span className="text-xs text-ink-muted">
                          {share != null
                            ? formatValue(share, "percent")
                            : unknown
                              ? "–"
                              : "no data"}
                        </span>
                        <Meter
                          value={share}
                          max={100}
                          tone="level"
                          className="w-full"
                        />
                      </span>
                    </td>
                  )}
                  {columns.map((app, i) => {
                    const found = cells[i];
                    return (
                      <td
                        key={app.id}
                        className={cx(cell, startsProject(i) && groupStart)}
                      >
                        <span className={cx("block", faded(found))}>
                          {found ? (
                            <VersionCell
                              cell={found}
                              app={app}
                              server={server}
                            />
                          ) : (
                            <Empty />
                          )}
                        </span>
                      </td>
                    );
                  })}
                </tr>
              );
            })}
          </tbody>
        ))}
      </table>
    </div>
  );
};

// The state chips: All, then every state, each a filter. Unknown shows only
// when some cell is.
export const StateChips = ({
  board,
  href,
  note
}: {
  board: Board;
  href: (state: string | undefined) => string;
  // What the grid shows, at the far end.
  note?: React.ReactNode;
}) => {
  const total = Object.values(board.summary).reduce((a, b) => a + b, 0);
  return (
    // biome-ignore lint/a11y/useSemanticElements: a group of links, not form controls, so not a fieldset
    <div
      className="flex flex-wrap items-center gap-2 border-b border-line px-4 py-3"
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
        const count = board.summary[state] ?? 0;
        if (state === "unknown" && count === 0 && board.state !== state)
          return null;
        return (
          <Chip
            key={state}
            label={LABELS[state] ?? state}
            count={count}
            state={state}
            current={board.state === state}
            href={href(board.state === state ? undefined : state)}
          />
        );
      })}
      {note && <span className="ms-auto text-xs text-ink-muted">{note}</span>}
    </div>
  );
};
