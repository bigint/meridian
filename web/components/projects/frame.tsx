import { useQuery } from "@tanstack/react-query";
import { createContext, use } from "react";
import { useCrumbs } from "@/components/crumbs";
import { Icon } from "@/components/icon";
import { Link } from "@/components/link";
import { PageHeader } from "@/components/page";
import { Pending, settled } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { type PathTab, PathTabs } from "@/components/ui/path-tabs";
import { queries } from "@/lib/api/queries";
import type { components } from "@/lib/api/schema";
import { useIdParam } from "@/lib/navigation";
import { pluralize } from "@/lib/text";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";
import { healthOf } from "./data";
import { HealthBadge } from "./parts";

type Project = components["schemas"]["ProjectDetail"];

const ProjectContext = createContext<Project | null>(null);

// useProject is the project the frame around the page has read.
export const useProject = (): Project => {
  const project = use(ProjectContext);
  if (!project) throw new Error("useProject is only for pages in ProjectFrame");
  return project;
};

// useProjectCrumbs names the page: Projects, this project, then the page's
// own, and the tab after them.
export const useProjectCrumbs = (
  ...more: { label: string; href?: string }[]
) => {
  const project = useProject();
  useDocumentTitle(titleOf(more.at(-1)?.label, project.name, "Project"));
  useCrumbs([
    { label: "Projects", href: "/projects" },
    {
      label: project.name,
      href: `/projects/${project.id}`,
      switch: { kind: "project", id: project.id }
    },
    ...more
  ]);
};

// ProjectFrame is what every page of one project shares: its name and
// health, where its services run, and the tabs. The pages under it come
// once the project is read.
export const ProjectFrame = ({ children }: { children: React.ReactNode }) => {
  const id = useIdParam();
  const read = useQuery(queries.project(id));
  const board = useQuery(queries.board({ project: id }));
  const project = read.data;
  // The header names the servers its services run on, from the board.
  if (!project || !settled([board])) {
    return (
      <div data-wide="">
        <Pending queries={[read]} />
      </div>
    );
  }

  const services = project.services;
  const health = healthOf(services);
  // The servers that run one of its services, as the board places them.
  const serviceIds = new Set(services.map((s) => s.id));
  const serverIds = [
    ...new Set(
      (board.data?.cells ?? [])
        .filter((c) => serviceIds.has(c.service_id) && c.state !== "missing")
        .map((c) => c.server_id)
    )
  ];
  const serverName = (sid: string) =>
    board.data?.servers.find((s) => s.id === sid)?.short_name ??
    `server ${sid}`;
  const domains = new Set(
    services.flatMap((s) => (s.domain ? [s.domain] : []))
  );
  // The project pages' tabs, by the path under /projects/[id]: Services is
  // the project page itself.
  const tabs: PathTab[] = [
    { path: "", label: "Services", count: services.length },
    { path: "metrics", label: "Metrics" },
    { path: "observability", label: "Observability" },
    { path: "settings", label: "Settings" }
  ];

  return (
    <div data-wide="" className="flex flex-col gap-5">
      <PageHeader
        title={project.name}
        icon="projects"
        badge={
          services.length > 0 && health.tone !== "ok" ? (
            <HealthBadge health={health} />
          ) : undefined
        }
        meta={
          <>
            <span>{pluralize(services.length, "service")}</span>
            {serverIds.length > 0 && (
              <span>
                on{" "}
                {serverIds.map((sid, i) => (
                  <span key={sid}>
                    {i > 0 && ", "}
                    <Link href={`/servers/${sid}`}>{serverName(sid)}</Link>
                  </span>
                ))}
              </span>
            )}
            {domains.size > 0 && (
              <span>{pluralize(domains.size, "domain")}</span>
            )}
          </>
        }
      >
        <ButtonLink href={`/projects/${project.id}/new`} variant="primary">
          <Icon name="plus" /> Add service
        </ButtonLink>
      </PageHeader>
      <PathTabs label="Project" base={`/projects/${project.id}`} tabs={tabs} />
      <ProjectContext value={project}>{children}</ProjectContext>
    </div>
  );
};
