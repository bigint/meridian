import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ProjectDangerView } from "@/views/shell/projects/id/tabs/settings/danger/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="project" tab="Danger zone" />
      <ProjectDangerView />
    </>
  );
};

export const Route = createFileRoute(
  "/_shell/projects/$id/_tabs/settings/danger"
)({
  staticData: { title: "Danger zone · Project settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
