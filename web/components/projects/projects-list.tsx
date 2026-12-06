import { useQueries, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Badge, EmptyPage, PageHeader } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { Segmented, segmentClass } from "@/components/ui/segmented";
import { queries } from "@/lib/api/queries";
import { cx } from "@/lib/cx";
import { pluralize } from "@/lib/text";
import { healthOfRead, tally } from "./data";
import { ProjectCard } from "./project-card";
import type { ProjectRow } from "./project-row";
import { ProjectsTable } from "./projects-table";

type Sort = "recent" | "name";
type View = "cards" | "table";

const SORTS: { key: Sort; label: string }[] = [
  { key: "recent", label: "Recently deployed" },
  { key: "name", label: "Name" }
];

// Projects: every project with its services, health and newest deploy, or
// the way to start the first one.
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
  const board = useQuery(queries.board({}));

  const rows: ProjectRow[] = list.map((project, i) => {
    const detail = details[i];
    const newest = project.last_deploy;
    return {
      project,
      services: detail?.data?.services,
      health: healthOfRead({
        data: detail?.data,
        error: detail?.error
      }),
      unread: !detail?.data && Boolean(detail?.error),
      newest,
      at: newest ? Date.parse(newest.created_at) : 0
    };
  });

  // Each card's services, health and servers come from the project and the
  // board, so the list waits for them and shows whole.
  if (!projects || !settled([...details, board]))
    return <Pending queries={[read]} />;
  if (projects.length === 0) return <NoProjects />;

  const query = filter.trim();
  const needle = query.toLowerCase();
  const shown = rows
    .filter(
      (r) =>
        needle === "" ||
        r.project.name.toLowerCase().includes(needle) ||
        r.services?.some((s) => s.name.toLowerCase().includes(needle))
    )
    .sort((a, b) =>
      sort === "name"
        ? a.project.name.localeCompare(b.project.name)
        : b.at - a.at
    );

  const all = rows.flatMap((r) => r.services ?? []);
  const { active, busy, failed } = tally(all);
  const servers = board.data?.servers.length;
  // What the list says when the filter leaves nothing, with the way back.
  const noMatch = (
    <span>
      No projects match &ldquo;{query}&rdquo;.{" "}
      <button
        type="button"
        className="cursor-pointer text-accent underline decoration-ink-subtle underline-offset-2 hover:decoration-current"
        onClick={() => setFilter("")}
      >
        Clear filter
      </button>
    </span>
  );

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh />
      <PageHeader
        title="Projects"
        badge={<Badge>{projects.length}</Badge>}
        meta={
          <span>
            {pluralize(all.length, "service")}
            {servers !== undefined &&
              servers > 0 &&
              ` across ${pluralize(servers, "server")}`}
            {all.length > 0 &&
              `. ${active} ${active === 1 ? "is" : "are"} active${busy > 0 ? `, ${busy} deploying` : ""}${failed > 0 ? `, ${failed} failed` : ""}.`}
          </span>
        }
      >
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> New project
        </ButtonLink>
      </PageHeader>

      <div className="flex flex-wrap items-center gap-3">
        <div className="relative max-w-sm min-w-60 flex-1">
          <Icon
            name="search"
            className="pointer-events-none absolute start-2.5 top-2.5 size-4 text-ink-subtle"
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
        <div className="flex flex-col gap-3">
          {shown.length === 0 && (
            <p className="text-sm text-ink-muted">{noMatch}</p>
          )}
          <section
            className="grid grid-cols-auto-md gap-4"
            aria-label="Projects"
          >
            {shown.map((r) => (
              <ProjectCard key={r.project.id} row={r} />
            ))}
          </section>
        </div>
      ) : (
        <div className="flex flex-col gap-2">
          <ProjectsTable rows={shown} empty={noMatch} />
          <p className="text-xs text-ink-muted">
            {pluralize(shown.length, "project")} · sorted by{" "}
            {SORTS.find((s) => s.key === sort)?.label.toLowerCase()}
          </p>
        </div>
      )}
    </div>
  );
};

const NoProjects = () => {
  return (
    <EmptyPage
      title="No projects yet"
      icon="projects"
      action={
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> New project
        </ButtonLink>
      }
    >
      A project holds the services that make up one thing you run. Deploy a
      GitHub repo or a Docker image to start one.
    </EmptyPage>
  );
};
