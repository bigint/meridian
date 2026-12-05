import { createFileRoute } from "@tanstack/react-router";
import { ServersGate } from "@/components/no-servers";
import { ShellNotFound } from "@/components/route-states";
import { TrafficView } from "@/views/shell/traffic/view";

const Page = () => {
  return (
    <ServersGate title="Traffic" href="/traffic">
      <TrafficView tab="overview" />
    </ServersGate>
  );
};

export const Route = createFileRoute("/_shell/traffic/")({
  staticData: { title: "Traffic · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
