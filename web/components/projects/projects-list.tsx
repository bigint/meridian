"use client";

import { useQueries, useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { formatValue } from "@/components/charts/format";
import { HistoryState, historyCode } from "@/components/charts/history-state";
import { Sparkline } from "@/components/charts/sparkline";
import { StatGrid, StatTile } from "@/components/charts/stat-tile";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Badge, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { wentLive } from "@/components/service/deployment";
import { ButtonLink } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { Table, TableWrap } from "@/components/ui/table";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";
import {
  change,
  healthOf,
  type ServiceSummary,
  serviceLook,
  shortDate,
  tileOf
} from "./data";
import { Dot, HealthBadge, PageHead, Tile } from "./parts";

type Project = components["schemas"]["Project"];
type Last = components["schemas"]["LastDeploy"];
type Sort = "recent" | "name" | "requests";
type View = "cards" | "table";

const SORTS: { key: Sort; label: string }[] = [
  { key: "recent", label: "Recently deployed" },
  { key: "name", label: "Name" },
  { key: "requests", label: "Requests" }
];
const DAY = 86_400_000;

const deployTone = (status: string) =>
  status === "active" || status === "removed"
    ? "ok"
    : status === "failed" || status === "crashed"
      ? "bad"
      : status === "cancelled"
        ? "mute"
        : "info";

// What a project's newest deployment says, for its card and table row.
const lastDeploy = (d: Last | undefined) => {
  if (!d) return undefined;
  const tone = deployTone(d.status);
  const when =
    d.status === "failed" ? (
      <>
        failed <TimeAgo time={d.created_at} />
      </>
    ) : d.status === "building" ||
      d.status === "deploying" ||
      d.status === "queued" ? (
      <>{d.status} now</>
    ) : (
      <TimeAgo time={d.created_at} />
    );
  return { tone, when, label: `${d.service.name} #${d.id}`, id: d.id } as const;
};

// Projects: every project with its services, health, and last day of
// traffic, or the way to start the first one.
export const ProjectsList = () => {
  useCrumbs([{ label: "Projects", href: "/projects" }]);
  const read = useQuery(queries.projects());
  const [filter, setFilter] = useState("");
  const [sort, setSort] = useState<Sort>("recent");
  const [view, setView] = useState<View>("cards");

  const projects = read.data?.projects;
  const list = projects ?? [];
  const details = useQueries({
    queries: list.map((p) => queries.project(p.id))
  });
  const summaries = useQueries({
    queries: list.map((p) =>
      queries.historySummary({ scope: "project", id: p.id, range: "24h" })
    )
  });
  const fleet = useQuery(
    queries.historySummary({ scope: "fleet", range: "24h" })
  );
  const board = useQuery(queries.board({}));
  const deploys = useQuery(queries.recentDeployments({ limit: 100 }));

  // The week's deploy count reads the newest 100 fleet-wide.
  const capped = (deploys.data?.deployments.length ?? 0) >= 100;
  const rows = list.map((project, i) => {
    const services: ServiceSummary[] = details[i]?.data?.services ?? [];
    const summary = summaries[i]?.data;
    const newest = project.last_deploy;
    return {
      project,
      services,
      summary,
      requests: tileOf(summary, "requests"),
      cpu: tileOf(summary, "cpu"),
      memory: tileOf(summary, "memory"),
      error: summaries[i]?.error,
      newest,
      at: newest ? Date.parse(newest.created_at) : 0
    };
  });

  if (!projects) return <Pending queries={[read]} />;
  if (projects.length === 0) return <NoProjects />;

  const off = historyCode(fleet.error);
  const needle = filter.trim().toLowerCase();
  const shown = rows
    .filter(
      (r) =>
        needle === "" ||
        r.project.name.toLowerCase().includes(needle) ||
        r.services.some((s) => s.name.toLowerCase().includes(needle))
    )
    .sort((a, b) =>
      sort === "name"
        ? a.project.name.localeCompare(b.project.name)
        : sort === "requests"
          ? (b.requests?.value ?? -1) - (a.requests?.value ?? -1)
          : b.at - a.at
    );

  const all = rows.flatMap((r) => r.services);
  const up = all.filter((s) => s.status === "active").length;
  const busy = all.filter(
    (s) =>
      s.status === "queued" ||
      s.status === "building" ||
      s.status === "deploying"
  ).length;
  const failed = all.filter(
    (s) => s.status === "failed" || s.status === "crashed"
  ).length;
  const servers = board.data?.servers.length;

  const week = (deploys.data?.deployments ?? []).filter(
    (d) => Date.now() - Date.parse(d.created_at) < 7 * DAY
  );
  const weekFailed = week.filter((d) => d.status === "failed").length;
  // Went live: still active, or since replaced by a newer deploy.
  const weekOk = week.filter(wentLive).length;
  const weekBusy = week.filter(
    (d) =>
      d.status === "queued" ||
      d.status === "building" ||
      d.status === "deploying"
  ).length;
  const perDay = Array.from({ length: 7 }, (_, i) => {
    const start = Date.now() - (7 - i) * DAY;
    return week.filter((d) => {
      const t = Date.parse(d.created_at);
      return t >= start && t < start + DAY;
    }).length;
  });
  const requests = tileOf(fleet.data, "requests");
  const errors = tileOf(fleet.data, "error_rate");

  return (
    <div className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHead
        title="Projects"
        badge={<Badge>{projects.length}</Badge>}
        meta={
          <span>
            {pluralize(all.length, "service")}
            {servers !== undefined &&
              servers > 0 &&
              ` across ${pluralize(servers, "server")}`}
            {all.length > 0 &&
              `. ${up} ${up === 1 ? "is" : "are"} up${busy > 0 ? `, ${busy} deploying` : ""}${failed > 0 ? `, ${failed} failing` : ""}.`}
          </span>
        }
      >
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> New project
        </ButtonLink>
      </PageHead>

      <StatGrid label="Summary">
        <StatTile
          label="Services"
          value={all.length}
          delta={{ text: `${up} up`, tone: "flat" }}
          tone="ok"
          note={`${busy} deploying · ${failed} failed`}
        />
        {!off && (
          <>
            <HistoryTile
              label="Requests"
              read={fleet}
              render={() => (
                <StatTile
                  label="Requests"
                  value={formatValue(requests?.value, "count")}
                  delta={change(requests, "up")}
                  spark={requests?.spark ?? []}
                  note="last 24 h, vs. the day before"
                />
              )}
            />
            <HistoryTile
              label="Error rate"
              read={fleet}
              render={() => (
                <StatTile
                  label="Error rate"
                  value={formatValue(errors?.value, "percent")}
                  delta={change(errors, "down")}
                  spark={errors?.spark ?? []}
                  tone="bad"
                  note="5xx, last 24 h"
                />
              )}
            />
          </>
        )}
        <StatTile
          label="Deploys this week"
          value={`${week.length}${capped ? "+" : ""}`}
          delta={{ text: `${weekOk} went live`, tone: "flat" }}
          spark={perDay}
          tone="2"
          note={`${weekFailed} failed${weekBusy > 0 ? ` · ${weekBusy} in progress` : ""}`}
        />
      </StatGrid>
      {off && <HistoryState query={fleet}>{() => null}</HistoryState>}

      <div className="flex flex-wrap items-center gap-3">
        <div className="relative max-w-sm min-w-60 flex-1">
          <Icon
            name="search"
            className="pointer-events-none absolute start-2.5 top-2.5 size-4 text-ink-faint"
          />
          <input
            type="search"
            aria-label="Search projects"
            placeholder="Filter by project or service name"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            className="w-full ps-8"
          />
        </div>
        <div className="inline-flex items-center gap-2 text-xs text-ink-muted">
          <span id="sort-label">Sort</span>
          <Segmented role="group" aria-labelledby="sort-label">
            {SORTS.map((s) => (
              <button
                key={s.key}
                type="button"
                aria-pressed={sort === s.key}
                onClick={() => setSort(s.key)}
                className={segmentClass()}
              >
                {s.label}
              </button>
            ))}
          </Segmented>
        </div>
        <Segmented role="group" aria-label="View" className="ms-auto">
          {(["cards", "table"] as const).map((v) => (
            <button
              key={v}
              type="button"
              aria-pressed={view === v}
              onClick={() => setView(v)}
              className={cx(segmentClass(), "capitalize")}
            >
              {v}
            </button>
          ))}
        </Segmented>
      </div>

      {view === "cards" ? (
        <section
          className="grid grid-cols-[repeat(auto-fit,minmax(min(340px,100%),1fr))] gap-4"
          aria-label="Projects"
        >
          {shown.map((r) => (
            <ProjectCard key={r.project.id} row={r} off={off !== null} />
          ))}
          <Link
            href="/projects/new"
            className="flex min-h-60 flex-col items-center justify-center gap-2 rounded-tile border border-dashed border-line p-6 text-center hover:border-accent"
          >
            <Tile icon="plus" />
            <span className="font-medium">New project</span>
            <span className="text-xs text-ink-muted">
              Deploy a GitHub repository or a Docker image, or start empty.
            </span>
          </Link>
        </section>
      ) : (
        <div className="flex flex-col gap-2">
          <TableWrap>
            <Table>
              <thead>
                <tr>
                  <th scope="col">Project</th>
                  <th scope="col">Services</th>
                  <th scope="col">Health</th>
                  <th scope="col">Last deploy</th>
                  {!off && (
                    <>
                      <th scope="col" className="text-end">
                        Requests · 24h
                      </th>
                      <th scope="col" className="text-end">
                        CPU · 24h avg
                      </th>
                      <th scope="col" className="text-end">
                        Memory · 24h avg
                      </th>
                    </>
                  )}
                  <th scope="col" className="text-end">
                    Created
                  </th>
                </tr>
              </thead>
              <tbody>
                {shown.map((r) => {
                  const deploy = lastDeploy(r.newest);
                  return (
                    <tr key={r.project.id}>
                      <th scope="row">
                        <Link href={`/projects/${r.project.id}`}>
                          {r.project.name}
                        </Link>
                      </th>
                      <td>
                        <div className="flex flex-wrap gap-x-3 gap-y-1">
                          {r.services.map((s) => (
                            <span
                              key={s.id}
                              className="inline-flex items-center gap-1.5"
                            >
                              <Dot tone={serviceLook(s.status).tone} />
                              {s.name}
                            </span>
                          ))}
                        </div>
                      </td>
                      <td>
                        <HealthBadge health={healthOf(r.services)} />
                      </td>
                      <td className="whitespace-nowrap">
                        {deploy ? (
                          <>
                            <Link
                              href={`/deployments/${deploy.id}`}
                              className="font-mono"
                            >
                              {deploy.label}
                            </Link>{" "}
                            <span className="text-xs">{deploy.when}</span>
                          </>
                        ) : (
                          <span className="text-ink-faint">None yet</span>
                        )}
                      </td>
                      {!off && (
                        <>
                          <td className="text-end whitespace-nowrap">
                            <span className="inline-flex items-center gap-2.5">
                              <Sparkline
                                points={r.requests?.spark ?? []}
                                className="block h-5 w-20"
                                label={`${r.project.name} requests over 24 hours`}
                              />
                              {formatValue(r.requests?.value, "count")}
                            </span>
                          </td>
                          <td className="text-end">
                            {formatValue(r.cpu?.value, "cores")}
                          </td>
                          <td className="text-end">
                            {formatValue(r.memory?.value, "bytes")}
                          </td>
                        </>
                      )}
                      <td className="text-end text-xs whitespace-nowrap">
                        {shortDate(r.project.created_at)}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </Table>
          </TableWrap>
          <p className="text-xs text-ink-muted">
            {pluralize(shown.length, "project")} · sorted by{" "}
            {SORTS.find((s) => s.key === sort)?.label.toLowerCase()}
          </p>
        </div>
      )}
    </div>
  );
};

// A tile that reads history: the tile with data, a spinner while it loads.
const HistoryTile = <T,>({
  label,
  read,
  render
}: {
  label: string;
  read: { isPending: boolean; error: unknown; data: T | undefined };
  render: () => React.ReactNode;
}) => {
  if (read.data !== undefined) return render();
  return (
    <StatTile label={label} value="—">
      <HistoryState query={{ ...read, data: undefined }}>
        {() => null}
      </HistoryState>
    </StatTile>
  );
};

type Row = {
  project: Project;
  services: ServiceSummary[];
  requests: ReturnType<typeof tileOf>;
  cpu: ReturnType<typeof tileOf>;
  memory: ReturnType<typeof tileOf>;
  newest: Last | undefined;
  error: unknown;
};

const ProjectCard = ({ row, off }: { row: Row; off: boolean }) => {
  const { project, services } = row;
  const deploy = lastDeploy(row.newest);
  const failed = !off && row.error !== null && row.error !== undefined;
  return (
    <div className="flex flex-col rounded-tile border border-line bg-canvas hover:border-line-strong">
      {failed && (
        <div className="border-b border-line px-4 py-2">
          <HistoryState
            query={{ isPending: false, error: row.error, data: undefined }}
          >
            {() => null}
          </HistoryState>
        </div>
      )}
      <Link href={`/projects/${project.id}`} className="flex flex-1 flex-col">
        <div className="flex flex-col gap-3 p-4 pb-0">
          <div className="flex items-start gap-2.5">
            <Tile icon="projects" />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <h2 className="truncate text-sm font-semibold">{project.name}</h2>
              <span className="text-xs text-ink-muted">
                {pluralize(project.services_count, "service")} · created{" "}
                {shortDate(project.created_at)}
              </span>
            </div>
            <HealthBadge health={healthOf(services)} />
          </div>
          <div className="flex flex-wrap gap-1.5">
            {services.map((s) => {
              const look = serviceLook(s.status);
              return (
                <span
                  key={s.id}
                  className="inline-flex h-6 items-center gap-1.5 rounded-full border border-line px-2 text-xs"
                >
                  <Dot tone={look.tone} />
                  <b className="font-medium">{s.name}</b>
                  <span className="text-ink-muted">{look.word}</span>
                </span>
              );
            })}
          </div>
          {!off && !row.error && (
            <>
              <div className="flex flex-col gap-1">
                <div className="flex items-baseline justify-between gap-2 text-xs text-ink-muted">
                  <span>Requests · 24h</span>
                  <span className="text-sm font-semibold text-ink">
                    {formatValue(row.requests?.value, "count")}
                  </span>
                </div>
                <Sparkline
                  points={row.requests?.spark ?? []}
                  className="block h-9 w-full"
                  label={`${project.name} requests over 24 hours, ${formatValue(row.requests?.value, "count")} in all`}
                />
              </div>
              <div className="grid grid-cols-2 gap-3 text-xs text-ink-muted">
                <div className="flex justify-between">
                  <span>CPU · 24h avg</span>
                  <span className="text-ink">
                    {formatValue(row.cpu?.value, "cores")}
                  </span>
                </div>
                <div className="flex justify-between">
                  <span>Memory · 24h avg</span>
                  <span className="text-ink">
                    {formatValue(row.memory?.value, "bytes")}
                  </span>
                </div>
              </div>
            </>
          )}
        </div>
        <div className="mt-3.5 flex items-center gap-2 border-t border-line px-4 py-2.5 text-xs text-ink-muted">
          {deploy ? (
            <>
              <Dot tone={deploy.tone} />
              <span className="min-w-0 truncate">
                Last deploy{" "}
                <span className="font-mono text-ink">{deploy.label}</span>
                {" · "}
                {deploy.when}
              </span>
            </>
          ) : (
            <span>No deploys yet</span>
          )}
          <Icon name="next" className="ms-auto size-3.5 shrink-0" />
        </div>
      </Link>
    </div>
  );
};

const NoProjects = () => {
  return (
    <div className="mx-auto flex max-w-md flex-col items-center gap-4 pt-16 text-center">
      <span className="grid size-12 place-items-center rounded-lg border border-line text-ink-muted">
        <Icon name="projects" size={22} />
      </span>
      <div className="flex flex-col gap-1">
        <h1 className="text-lg font-semibold">No projects yet</h1>
        <p className="text-ink-muted">
          A project holds the services that make up one thing you run. Deploy a
          GitHub repo or a Docker image to start one.
        </p>
      </div>
      <ButtonLink href="/projects/new" variant="primary">
        <Icon name="plus" /> New project
      </ButtonLink>
    </div>
  );
};
