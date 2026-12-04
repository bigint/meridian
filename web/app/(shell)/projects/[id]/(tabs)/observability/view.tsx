"use client";

import { Explorer } from "@/components/explorer/explorer";
import { useProject, useProjectCrumbs } from "@/components/projects/frame";

// A project's Observability tab: the explorer over its logs, build logs and
// requests.
export const ObservabilityView = () => {
  const project = useProject();
  useProjectCrumbs({ label: "Observability" });
  return (
    <Explorer
      projectId={project.id}
      services={project.services.map((s) => ({ id: s.id, name: s.name }))}
    />
  );
};
