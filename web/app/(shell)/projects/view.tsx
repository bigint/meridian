"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { Icon } from "@/components/icon";
import { PageHeader, TimeAgo } from "@/components/page";
import { Pending } from "@/components/pending";
import { ButtonLink } from "@/components/ui/button";
import { Table, TableWrap } from "@/components/ui/table";
import { queries } from "@/lib/api/queries";

// Projects: every project, or the way to start the first one.
export function ProjectsView() {
  const read = useQuery(queries.projects());
  if (!read.data) return <Pending queries={[read]} />;
  const { projects } = read.data;
  if (projects.length === 0) {
    return (
      <div className="mx-auto flex max-w-md flex-col items-center gap-4 pt-16 text-center">
        <span className="grid size-12 place-items-center rounded-lg border border-line text-ink-muted">
          <Icon name="projects" size={22} />
        </span>
        <div className="flex flex-col gap-1">
          <h1 className="text-lg font-semibold">No projects yet</h1>
          <p className="text-ink-muted">
            A project holds the services that make up one thing you run. Deploy
            a GitHub repo or a Docker image to start one.
          </p>
        </div>
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> New project
        </ButtonLink>
      </div>
    );
  }
  return (
    <>
      <PageHeader
        title="Projects"
        meta="Each holds the services that make up one thing you run."
      >
        <ButtonLink href="/projects/new" variant="primary">
          <Icon name="plus" /> New project
        </ButtonLink>
      </PageHeader>
      <TableWrap>
        <Table>
          <thead>
            <tr>
              <th scope="col">Project</th>
              <th scope="col" className="text-end">
                Services
              </th>
              <th scope="col">Made</th>
            </tr>
          </thead>
          <tbody>
            {projects.map((project) => (
              <tr key={project.id}>
                <th scope="row">
                  <Link href={`/projects/${project.id}`}>{project.name}</Link>
                </th>
                <td className="text-end">{project.services_count}</td>
                <td className="whitespace-nowrap">
                  <TimeAgo time={project.created_at} />
                </td>
              </tr>
            ))}
          </tbody>
        </Table>
      </TableWrap>
    </>
  );
}
