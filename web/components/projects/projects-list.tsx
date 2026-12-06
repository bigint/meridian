import { useQueries, useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Badge, EmptyPage, PageHeader } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";
import { healthOfRead, tally } from "./data";
import { ProjectCard } from "./project-card";
import type { ProjectRow } from "./project-row";

// Projects: every project with its services, health and newest deploy, or
// the way to start the first one.
export const ProjectsList = () => {
  useCrumbs([{ label: "Projects", href: "/projects" }]);
  const read = useQuery(queries.projects());

  const projects = read.data?.projects;
  const list = projects ?? [];
  const details = useQueries({
    queries: list.map((p) => queries.project(p.id))
  });
  const board = useQuery(queries.board({}));

  const rows: ProjectRow[] = list.map((project, i) => {
    const detail = details[i];
    return {
      project,
      services: detail?.data?.services,
      health: healthOfRead({
        data: detail?.data,
        error: detail?.error
      }),
      unread: !detail?.data && Boolean(detail?.error),
      newest: project.last_deploy
    };
  });

  // Each card's services, health and servers come from the project and the
  // board, so the list waits for them and shows whole.
  if (!projects || !settled([...details, board]))
    return <Pending queries={[read]} />;
  if (projects.length === 0) return <NoProjects />;

  const all = rows.flatMap((r) => r.services ?? []);
  const { active, busy, failed } = tally(all);
  const servers = board.data?.servers.length;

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

      <section className="grid grid-cols-auto-md gap-4" aria-label="Projects">
        {rows.map((r) => (
          <ProjectCard key={r.project.id} row={r} />
        ))}
      </section>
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
