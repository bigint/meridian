"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useCrumbs } from "@/components/crumbs";
import { PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { serviceLook } from "@/components/projects/data";
import { StateWord } from "@/components/projects/parts";
import { ServiceSummary } from "@/components/projects/service-summary";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import { imageChoice, repoChoice, SourcePicker } from "../../source-picker";
import { SourceStep } from "../../source-step";

// Add a service to a project: where it comes from, then its details, with
// what will be created beside them.
export const NewServiceView = () => {
  const id = useIdParam();
  const raw = useSearchParams().get("source");
  const source = raw === "image" ? "image" : "repo";
  const base = `/projects/${id}/new`;
  const read = useQuery(queries.project(id));
  const project = read.data;
  useCrumbs([
    { label: "Projects", href: "/projects" },
    { label: project?.name ?? "Project", href: `/projects/${id}` },
    { label: "Add service", href: base }
  ]);
  if (!project) return <Pending queries={[read]} />;
  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        title="Add service"
        meta={
          <>
            <span>
              to <Link href={`/projects/${project.id}`}>{project.name}</Link>
              {project.services.length > 0 && ", next to"}
            </span>
            {project.services.map((s) => (
              <StateWord
                key={s.id}
                tone={serviceLook(s.status).tone}
                word={s.name}
              />
            ))}
          </>
        }
      />
      <SourcePicker
        base={base}
        choices={[repoChoice, imageChoice]}
        current={source}
      />
      <SourceStep
        key={source}
        source={source}
        projectId={project.id}
        summary={(draft) => (
          <ServiceSummary
            draft={draft}
            position={project.services.length + 1}
            sharing={
              draft.kind === "repo"
                ? project.services
                    .filter(
                      (s) =>
                        s.source.kind === "repo" && s.source.repo === draft.repo
                    )
                    .map((s) => s.name)
                : []
            }
          />
        )}
      />
    </div>
  );
};
