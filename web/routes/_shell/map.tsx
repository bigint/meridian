import { createFileRoute } from "@tanstack/react-router";
import { ServersGate } from "@/components/no-servers";
import { ShellNotFound } from "@/components/route-states";
import { MapView } from "@/views/shell/map/view";

const Page = () => {
  return (
    <ServersGate title="Map" href="/map">
      <MapView />
    </ServersGate>
  );
};

export const Route = createFileRoute("/_shell/map")({
  staticData: { title: "Map · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
