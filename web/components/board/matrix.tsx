import { useMemo } from "react";
import { formatValue } from "@/components/charts/format";
import { Meter } from "@/components/charts/meter";
import { Sparkline } from "@/components/charts/sparkline";
import { Link } from "@/components/link";
import { StatusDot } from "@/components/ui/status";
import { NoValue } from "@/components/ui/text";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { ATTENTION, driftLook, type Look } from "@/lib/states";
import { sentenceCase } from "@/lib/text";
import { silentFor } from "./attention";
import { byId, type Cells, cellsOf } from "./cells";
import { VersionCell } from "./state";

type Board = components["schemas"]["Board"];
type BoardService = components["schemas"]["BoardService"];
type BoardServer = components["schemas"]["BoardServer"];
type BoardCell = components["schemas"]["BoardCell"];
type BoardGroup = components["schemas"]["BoardGroup"];

// Each server's CPU share now (null: none in the last few steps), and
// whether every reporting server is in the map.
export type ServerCpu = {
  byServer: Map<string, number | null>;
  complete: boolean;
};

// Each service's requests over the last day: the sparkline's points and the
// rate. complete says every service with traffic is in byService, so one that
// isn't served no HTTP.
export type ServiceRequests = {
  byService: Map<
    string,
    { points: readonly (readonly (number | null)[])[]; rate: number | null }
  >;
  complete: boolean;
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

// The worst state among a row's cells, in the order the attention list
// ranks them, then in sync when every cell is; null when there are none.
const worst = (cells: (BoardCell | undefined)[]): Look | null => {
  const found = [...ATTENTION].find((s) => cells.some((c) => c?.state === s));
  if (found) return driftLook(found);
  return cells.some((c) => c?.state === "in_sync")
    ? driftLook("in_sync")
    : null;
};

// The matrix's cells. The name column stays put while the grid scrolls
// sideways.
// Rows are ruled on their cells: a row's own border never paints in the
// separated-borders model every table uses.
const ruled =
  "cells:border-b cells:border-line [&>tbody:last-child>tr:last-child>*]:border-b-0";
const label = "text-xs font-medium whitespace-nowrap text-ink-muted";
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

// One cell of the grid: the version cell, quiet when the state filter
// doesn't pick it, or a dot where the service isn't placed.
const GridCell = ({
  board,
  found,
  service,
  server
}: {
  board: Board;
  found: BoardCell | undefined;
  service: BoardService;
  server: BoardServer | undefined;
}) => {
  if (!found) return <Empty />;
  return (
    <VersionCell
      cell={found}
      service={service}
      server={server}
      dim={Boolean(board.state) && found.state !== board.state}
    />
  );
};

// The version a service's active deployment runs, cut to 7 characters, with
// the whole of it as a tooltip.
const Release = ({ service }: { service: BoardService }) => {
  if (!service.release) return <NoValue />;
  return (
    // biome-ignore lint/a11y/noNoninteractiveTabindex: focus is how a keyboard reads the full version
    <span data-tooltip={service.release} tabIndex={0}>
      {service.release.slice(0, 7)}
    </span>
  );
};

// Services × servers: a row per service, each group's servers under a
// shared heading.
const ServicesGrid = ({
  board,
  cells,
  requests
}: {
  board: Board;
  cells: Cells;
  requests?: ServiceRequests | null;
}) => {
  const services = byId(board.services);
  const servers = byId(board.servers);
  const grouped = Boolean(board.group_by);
  const now = new Date();
  const rows = [...new Set(board.groups.flatMap((g) => g.rows))];
  const left = requests ? 4 : 3;
  return (
    <div className="relative overflow-x-auto">
      <table
        className={cx("w-full min-w-240 text-sm", ruled)}
        data-board-grid=""
      >
        <thead className="bg-surface">
          {(grouped || board.groups.length > 1) && (
            <tr>
              <th
                scope="col"
                colSpan={left}
                className={cx(sticky, "bg-surface py-1.5", label)}
              >
                {board.group_by ? sentenceCase(board.group_by) : "Servers"}
              </th>
              {board.groups.map((group, g) => (
                <th
                  // biome-ignore lint/suspicious/noArrayIndexKey: groups come in the board's order, and two may share a name
                  key={g}
                  scope="colgroup"
                  colSpan={group.columns.length}
                  className={cx(groupStart, "px-2 py-1.5 text-start", label)}
                >
                  {groupTitle(board, group)}
                </th>
              ))}
            </tr>
          )}
          <tr>
            <th scope="col" className={cx(sticky, "bg-surface py-2", label)}>
              Service
            </th>
            <th scope="col" className={headCell}>
              Project
            </th>
            <th scope="col" className={headCell}>
              Deployed
            </th>
            {requests && (
              <th scope="col" className={headCell}>
                Requests, 24h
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
                    key={id}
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
          {rows.map((serviceId) => {
            const service = services.get(serviceId);
            if (!service) return null;
            const found = board.groups.flatMap((g) =>
              g.columns.map((s) => cells(serviceId, s))
            );
            const dot = worst(found);
            const req = requests?.byService.get(serviceId);
            return (
              <tr key={serviceId} className={row}>
                <th scope="row" className={name}>
                  <span className="flex min-w-0 items-center gap-2">
                    {dot ? (
                      <StatusDot tone={dot.tone} label={dot.label} />
                    ) : (
                      <span className="size-2 shrink-0" />
                    )}
                    <Link
                      href={`/services/${serviceId}`}
                      className="truncate font-medium text-ink hover:text-accent"
                    >
                      {service.name}
                    </Link>
                  </span>
                </th>
                <td
                  className={cx(
                    cell,
                    "text-xs whitespace-nowrap text-ink-muted"
                  )}
                >
                  {service.project_name}
                </td>
                <td
                  className={cx(
                    cell,
                    "max-w-26 truncate font-mono text-xs text-ink-muted"
                  )}
                >
                  <Release service={service} />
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
                        {requests.complete ? (
                          "no HTTP"
                        ) : (
                          <NoValue label="Unknown" />
                        )}
                      </span>
                    )}
                  </td>
                )}
                {board.groups.map((group) =>
                  group.columns.map((serverId, i) => (
                    <td
                      key={serverId}
                      className={cx(cell, i === 0 && groupStart)}
                    >
                      <GridCell
                        board={board}
                        found={cells(serviceId, serverId)}
                        service={service}
                        server={servers.get(serverId)}
                      />
                    </td>
                  ))
                )}
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};

// Servers × services: a row per server, grouped, its service columns under
// their project.
const ServersGrid = ({
  board,
  cells,
  cpu
}: {
  board: Board;
  cells: Cells;
  cpu?: ServerCpu | null;
}) => {
  const services = byId(board.services);
  const servers = byId(board.servers);
  const grouped = Boolean(board.group_by);
  const columns = [...new Set(board.groups.flatMap((g) => g.columns))]
    .map((id) => services.get(id))
    .filter((a): a is BoardService => Boolean(a))
    .sort(
      (a, b) =>
        a.project_name.localeCompare(b.project_name) ||
        a.project_id.localeCompare(b.project_id) ||
        a.name.localeCompare(b.name)
    );
  const projects: { id: string; name: string; span: number }[] = [];
  for (const service of columns) {
    const prev = projects[projects.length - 1];
    if (prev && prev.id === service.project_id) prev.span += 1;
    else
      projects.push({
        id: service.project_id,
        name: service.project_name,
        span: 1
      });
  }
  const startsProject = (i: number) =>
    i === 0 || columns[i - 1]?.project_id !== columns[i]?.project_id;
  const left = cpu ? 3 : 2;
  return (
    <div className="relative overflow-x-auto">
      <table
        className={cx("w-full min-w-240 text-sm", ruled)}
        data-board-grid=""
      >
        <thead className="bg-surface">
          <tr>
            <th
              scope="col"
              colSpan={left}
              className={cx(sticky, "bg-surface py-1.5", label)}
            >
              Project
            </th>
            {projects.map((p) => (
              <th
                key={p.id}
                scope="colgroup"
                colSpan={p.span}
                className={cx(groupStart, "px-2 py-1.5 text-start", label)}
              >
                {p.name}
              </th>
            ))}
          </tr>
          <tr>
            <th scope="col" className={cx(sticky, "bg-surface py-2", label)}>
              Server
            </th>
            <th scope="col" className={headCell}>
              Location
            </th>
            {cpu && (
              <th scope="col" className={headCell}>
                CPU
              </th>
            )}
            {columns.map((service, i) => (
              <th
                key={service.id}
                scope="col"
                className={cx(
                  "px-2 py-2 text-start",
                  startsProject(i) && groupStart
                )}
              >
                <Link
                  href={`/services/${service.id}`}
                  className="block max-w-24 font-mono text-xs font-semibold wrap-anywhere text-ink hover:text-accent"
                  data-tooltip={service.name}
                >
                  {service.name}
                </Link>
              </th>
            ))}
          </tr>
        </thead>
        {board.groups.map((group, g) => (
          // biome-ignore lint/suspicious/noArrayIndexKey: groups come in the board's order, and two may share a name
          <tbody key={g}>
            {grouped && (
              <tr>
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
              const found = columns.map((service) =>
                cells(service.id, serverId)
              );
              const dot: Pick<Look, "tone" | "label"> = server.stale
                ? { tone: "warn", label: "Silent" }
                : (worst(found) ?? driftLook("in_sync"));
              const share = cpu?.byServer.get(serverId) ?? null;
              // A server past a truncated list may well be reporting.
              const unknown =
                cpu != null && !cpu.complete && !cpu.byServer.has(serverId);
              const place = [server.labels.provider, server.labels.region]
                .filter(Boolean)
                .join(" · ");
              return (
                <tr key={serverId} className={row}>
                  <th scope="row" className={name}>
                    <span className="flex min-w-0 items-center gap-2">
                      <StatusDot tone={dot.tone} label={dot.label} />
                      <Link
                        href={`/servers/${serverId}`}
                        className="truncate font-mono text-xs font-semibold text-ink hover:text-accent"
                        data-tooltip={server.name}
                      >
                        {serverLabel(server, false)}
                      </Link>
                      {server.stale && (
                        <span className="text-2xs text-ink-muted">silent</span>
                      )}
                    </span>
                  </th>
                  <td
                    className={cx(
                      cell,
                      "text-xs whitespace-nowrap text-ink-muted"
                    )}
                  >
                    {place || <NoValue />}
                  </td>
                  {cpu && (
                    <td className={cx(cell, "w-20")}>
                      <span className="flex flex-col gap-1">
                        <span className="text-xs text-ink-muted">
                          {share != null ? (
                            formatValue(share, "percent")
                          ) : unknown ? (
                            <NoValue label="Unknown" />
                          ) : (
                            "no data"
                          )}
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
                  {columns.map((service, i) => (
                    <td
                      key={service.id}
                      className={cx(cell, startsProject(i) && groupStart)}
                    >
                      <GridCell
                        board={board}
                        found={found[i]}
                        service={service}
                        server={server}
                      />
                    </td>
                  ))}
                </tr>
              );
            })}
          </tbody>
        ))}
      </table>
    </div>
  );
};

// The board as one table. Services × servers puts each group's servers
// under a shared heading; servers × services groups the rows, and its
// service columns sit under their project. Cells that don't match the state
// filter show quietly.
export const Matrix = ({
  board,
  requests,
  cpu
}: {
  board: Board;
  // Each service's requests, or null to leave the column out.
  requests?: ServiceRequests | null;
  // Each server's CPU share now, or null to leave the column out.
  cpu?: ServerCpu | null;
}) => {
  const cells = useMemo(() => cellsOf(board), [board]);
  return board.view === "services" ? (
    <ServicesGrid board={board} cells={cells} requests={requests} />
  ) : (
    <ServersGrid board={board} cells={cells} cpu={cpu} />
  );
};
