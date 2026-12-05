import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServerContainersView } from "@/views/shell/servers/id/containers/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Containers" />
      <ServerContainersView />
    </>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/containers")({
  staticData: { title: "Containers · Server · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
