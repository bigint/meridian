import { useQuery } from "@tanstack/react-query";
import { useCrumbs } from "@/components/crumbs";
import { Link } from "@/components/link";
import { PageHeader } from "@/components/page";
import { Pending } from "@/components/pending";
import { serviceLook } from "@/components/projects/data";
import { StateWord } from "@/components/projects/parts";
import { ServiceSummary } from "@/components/projects/service-summary";
import { queries } from "@/lib/api/queries";
import { useIdParam, useSearchParams } from "@/lib/navigation";
import { titleOf, useDocumentTitle } from "@/lib/use-document-title";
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
  useDocumentTitle(project && titleOf("Add service", project.name, "Project"));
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
              <StateWord key={s.id} {...serviceLook(s.status)} name={s.name} />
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
