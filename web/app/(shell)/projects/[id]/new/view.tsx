"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { useIdParam } from "@/lib/api/page";
import { queries } from "@/lib/api/queries";
import {
  BackToSources,
  imageChoice,
  repoChoice,
  SourcePicker
} from "../../source-picker";
import { SourceStep } from "../../source-step";

// Add a service to a project, in two steps: where it comes from, then its
// details.
export function NewServiceView() {
  const id = useIdParam();
  const raw = useSearchParams().get("source");
  const source = raw === "repo" || raw === "image" ? raw : undefined;
  const base = `/projects/${id}/new`;
  const read = useQuery(queries.project(id));
  const project = read.data;
  if (!project) return <Pending queries={[read]} />;
  return (
    <div className="mx-auto flex w-full max-w-xl flex-col gap-5 pt-4">
      <PageHeader
        title="Add service"
        meta={
          <>
            to{" "}
            <Link
              href={`/projects/${project.id}`}
              className="text-accent hover:underline"
            >
              {project.name}
            </Link>
          </>
        }
      />
      {source ? (
        <>
          <BackToSources base={base} />
          <SourceStep source={source} projectId={project.id} />
        </>
      ) : (
        <SourcePicker base={base} choices={[repoChoice, imageChoice]} />
      )}
    </div>
  );
}
