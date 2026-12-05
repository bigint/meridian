import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServerAppsView } from "@/views/shell/servers/id/apps/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Services" />
      <ServerAppsView />
    </>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/apps")({
  staticData: { title: "Services · Server · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
