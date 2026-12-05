import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServerLocationView } from "@/views/shell/servers/id/settings/location/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Location" />
      <ServerLocationView />
    </>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/settings/location")({
  staticData: { title: "Location · Server settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
