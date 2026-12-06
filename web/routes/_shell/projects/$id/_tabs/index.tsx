import { createFileRoute } from "@tanstack/react-router";
import { ProjectServices } from "@/components/projects/project-services";

export const Route = createFileRoute("/_shell/projects/$id/_tabs/")({
  staticData: { title: "Project · Meridian" },
  component: ProjectServices
});
