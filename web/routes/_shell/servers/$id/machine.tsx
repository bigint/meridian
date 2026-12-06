import { createFileRoute } from "@tanstack/react-router";
import { RecordTitle } from "@/components/record-title";
import { ShellNotFound } from "@/components/route-states";
import { ServerMachineView } from "@/views/shell/servers/id/machine/view";

const Page = () => {
  return (
    <>
      <RecordTitle kind="server" tab="Machine" />
      <ServerMachineView />
    </>
  );
};

export const Route = createFileRoute("/_shell/servers/$id/machine")({
  staticData: { title: "Machine · Server · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
