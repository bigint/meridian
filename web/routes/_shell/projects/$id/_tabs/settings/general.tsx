import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ProjectGeneralView } from "@/views/shell/projects/id/tabs/settings/general/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="project" tab="General settings" />
      <ProjectGeneralView />
    </>
  );
};

export const Route = createFileRoute(
  "/_shell/projects/$id/_tabs/settings/general"
)({
  staticData: { title: "General · Project settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
