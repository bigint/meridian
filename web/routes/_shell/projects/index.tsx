import { createFileRoute } from "@tanstack/react-router";
import { ProjectsList } from "@/components/projects/projects-list";

export const Route = createFileRoute("/_shell/projects/")({
  staticData: { title: "Projects · Meridian" },
  component: ProjectsList
});
