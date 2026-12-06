import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { NewProjectView } from "@/views/shell/projects/new/view";

const Page = () => {
  return <NewProjectView />;
};

export const Route = createFileRoute("/_shell/projects/new")({
  staticData: { title: "New project · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
