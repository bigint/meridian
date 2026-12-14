import { Explorer } from "@/components/explorer/explorer";
import { useProject, useProjectCrumbs } from "@/components/projects/frame";

export const ObservabilityView = () => {
  const project = useProject();
  useProjectCrumbs("Observability");
  return <Explorer projectId={project.id} services={project.services} />;
};
