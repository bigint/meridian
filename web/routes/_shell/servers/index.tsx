import { createFileRoute } from "@tanstack/react-router";
import { ServersGate } from "@/components/no-servers";
import { ShellNotFound } from "@/components/route-states";
import { ServersView } from "@/views/shell/servers/view";

const Page = () => {
  return (
    <ServersGate title="Servers" href="/servers">
      <ServersView />
    </ServersGate>
  );
};

export const Route = createFileRoute("/_shell/servers/")({
  staticData: { title: "Servers · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
