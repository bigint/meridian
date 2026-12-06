import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ProjectView } from "@/views/shell/projects/id/tabs/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="project" />
      <ProjectView />
    </>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/_tabs/")({
  staticData: { title: "Project · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
