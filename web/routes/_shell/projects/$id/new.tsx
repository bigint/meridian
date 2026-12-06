import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { NewServiceView } from "@/views/shell/projects/id/new/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Add service" />
      <NewServiceView />
    </>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/new")({
  staticData: { title: "Add service · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
