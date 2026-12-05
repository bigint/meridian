import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ProjectActivityView } from "@/views/shell/projects/id/tabs/activity/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Activity" />
      <ProjectActivityView />
    </>
  );
};

export const Route = createFileRoute("/_shell/projects/$id/_tabs/activity")({
  staticData: { title: "Activity · Project · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
