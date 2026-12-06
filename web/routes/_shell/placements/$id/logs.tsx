import { createFileRoute } from "@tanstack/react-router";
import { PlacementLogsView } from "@/views/shell/placements/id/logs/view";

export const Route = createFileRoute("/_shell/placements/$id/logs")({
  staticData: { title: "Logs · Meridian" },
  component: PlacementLogsView
});
