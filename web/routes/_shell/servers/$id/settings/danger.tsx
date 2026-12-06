import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServerDangerView } from "@/views/shell/servers/id/settings/danger/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Danger zone" />
      <ServerDangerView />
    </>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/settings/danger")({
  staticData: { title: "Danger zone · Server settings · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
