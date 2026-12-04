"use client";

import { useProject, useProjectCrumbs } from "@/components/projects/frame";
import { DangerCard } from "@/components/settings/danger-card";
import { SettingsTab } from "@/components/settings/layout";
import { useAction } from "@/lib/api/action";
import { pluralize } from "@/lib/text";
import { deleteProject } from "../../../../changes";

// A project's settings · Danger zone: deleting it, with its services.
export const ProjectDangerView = () => {
  const project = useProject();
  useProjectCrumbs(
    { label: "Settings", href: `/projects/${project.id}/settings` },
    { label: "Danger zone" }
  );
  // Meridian removes the services from their nodes.
  const remove = useAction({
    run: () => deleteProject(project.id),
    done: () => ({
      notice: "Project deleted, with its services.",
      to: "/projects"
    }),
    alert: true
  });
  const services = pluralize(project.services.length, "service");
  return (
    <SettingsTab title="Danger zone">
      <DangerCard
        id="delete"
        title="Delete project"
        what={`Delete ${project.name}`}
        detail={`Stops its ${services} and removes their containers from their nodes. Deploy history and variables go too.`}
        confirm={`Delete ${project.name} and its ${services}? Meridian removes them from their nodes.`}
        button="Delete project"
        pending={remove.isPending || remove.isSuccess}
        onConfirm={() => remove.mutate()}
      />
    </SettingsTab>
  );
};
