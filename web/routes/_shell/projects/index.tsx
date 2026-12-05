import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { ProjectsView } from "@/views/shell/projects/view";

const Page = () => {
  return <ProjectsView />;
};

export const Route = createFileRoute("/_shell/projects/")({
  staticData: { title: "Projects · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
