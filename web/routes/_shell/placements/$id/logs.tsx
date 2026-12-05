import { createFileRoute } from "@tanstack/react-router";
import { ShellNotFound } from "@/components/route-states";
import { PlacementLogsView } from "@/views/shell/placements/id/logs/view";

const Page = () => {
  return <PlacementLogsView />;
};

export const Route = createFileRoute("/_shell/placements/$id/logs")({
  staticData: { title: "Logs · Meridian" },
  component: Page,
  notFoundComponent: ShellNotFound
});
