import { createFileRoute } from "@tanstack/react-router";
import { ProjectCanvas } from "@/components/projects/project-canvas";

export const Route = createFileRoute("/_shell/projects/$id/_tabs/")({
  staticData: { title: "Project · Meridian" },
  component: ProjectCanvas
});
