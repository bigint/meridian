import { createFileRoute } from "@tanstack/react-router";
import { NewProjectView } from "@/views/shell/projects/new/view";

export const Route = createFileRoute("/_shell/projects/new")({
  staticData: { title: "New project · Meridian" },
  component: NewProjectView
});
