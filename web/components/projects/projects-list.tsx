import { useQueries, useQuery } from "@tanstack/react-query";
import { AutoRefresh } from "@/components/auto-refresh";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Badge, EmptyPage, PageHeader } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { queries } from "@/lib/api/queries";
import { can, useRole } from "@/lib/role";
import { pluralize } from "@/lib/text";
import { healthOfRead, tally } from "./data";
import { ProjectCard, type ProjectRow } from "./project-card";

export const ProjectsList = () => {
  useCrumbs([{ label: "Projects", href: "/projects" }]);
  const writes = can(useRole(), "member");
  const read = useQuery(queries.projects());

  const projects = read.data?.projects;
  const list = projects ?? [];
  const details = useQueries({
    queries: list.map((p) => queries.project(p.id))
  });
  const servers = useQuery({
    ...queries.servers(),
    select: (data) => data.servers.length
  });

  const rows: ProjectRow[] = list.map((project, i) => {
    const detail = details[i];
    return {
      project,
      services: detail?.data?.services,
      health: healthOfRead({
        data: detail?.data,
        error: detail?.error
      }),
      newest: project.last_deploy
    };
  });

  if (!projects || !settled([...details, servers]))
    return <Pending queries={[read]} />;
  if (projects.length === 0) return <NoProjects writes={writes} />;

  const all = rows.flatMap((r) => r.services ?? []);
  const { active, busy, failed } = tally(all);

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <AutoRefresh topics={["projects"]} />
      <PageHeader
        title="Projects"
        badge={<Badge>{projects.length}</Badge>}
        meta={
          <span>
            {pluralize(all.length, "service")}
            {!!servers.data && ` across ${pluralize(servers.data, "server")}`}
            {all.length > 0 &&
              `. ${active} ${active === 1 ? "is" : "are"} active${busy > 0 ? `, ${busy} deploying` : ""}${failed > 0 ? `, ${failed} failed` : ""}.`}
          </span>
        }
      >
        {writes && (
          <ButtonLink href="/projects/new" variant="primary">
            <Icon name="plus" /> New project
          </ButtonLink>
        )}
      </PageHeader>

      <section className="grid grid-cols-auto-md gap-4" aria-label="Projects">
        {rows.map((r) => (
          <ProjectCard key={r.project.id} row={r} />
        ))}
      </section>
    </div>
  );
};

const NoProjects = ({ writes }: { writes: boolean }) => {
  return (
    <EmptyPage
      title="No projects yet"
      icon="projects"
      action={
        writes ? (
          <ButtonLink href="/projects/new" variant="primary">
            <Icon name="plus" /> New project
          </ButtonLink>
        ) : undefined
      }
    >
      A project holds the services that make up one thing you run. Deploy a
      GitHub repo or a Docker image to start one.
    </EmptyPage>
  );
};
