"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useCrumbs } from "@/components/crumbs";
import { Explorer } from "@/components/explorer/explorer";
import { Icon } from "@/components/icon";
import { Pending } from "@/components/pending";
import { healthOf, shortDate } from "@/components/projects/data";
import {
  HealthBadge,
  PageHead,
  ProjectTabs,
  Tile
} from "@/components/projects/parts";
import { ButtonLink } from "@/components/ui/button";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { pluralize } from "@/lib/text";

// A project's Observability tab: the explorer over its logs, build logs and
// requests.
export const ObservabilityView = () => {
  const id = useIdParam();
  const read = useQuery(queries.project(id));
  const project = read.data;
  useCrumbs([
    { label: "Projects", href: "/projects" },
    { label: project?.name ?? "Project", href: `/projects/${id}` },
    { label: "Observability" }
  ]);
  const board = useQuery(queries.board({ project: id }));
  if (!project) return <Pending queries={[read]} />;

  const services = project.services;
  const health = healthOf(services);
  const apps = board.data?.apps.filter((a) => a.project_id === id) ?? [];
  const appIds = new Set(
    apps.filter((a) => services.some((s) => s.name === a.name)).map((a) => a.id)
  );
  const serverIds = [
    ...new Set(
      (board.data?.groups.flatMap((g) => g.cells) ?? [])
        .filter((c) => appIds.has(c.app_id) && c.state !== "missing")
        .map((c) => c.server_id)
    )
  ];
  const serverName = (sid: number) =>
    board.data?.servers.find((s) => s.id === sid)?.short_name ??
    `server ${sid}`;
  const domains = new Set(
    services.flatMap((s) => (s.domain ? [s.domain] : []))
  );

  return (
    <div className="flex flex-col gap-5">
      <PageHead
        title={project.name}
        lead={<Tile icon="projects" />}
        badge={
          services.length > 0 && health.tone !== "ok" ? (
            <HealthBadge health={health} />
          ) : undefined
        }
        meta={
          <>
            <span>
              {pluralize(services.length, "service")} · created{" "}
              {shortDate(project.created_at)}
            </span>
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
      </PageHead>

      <ProjectTabs id={id} current="observability" count={services.length} />

      <Explorer
        projectId={id}
        projectName={project.name}
        services={services.map((s) => ({ id: s.id, name: s.name }))}
      />
    </div>
  );
};
