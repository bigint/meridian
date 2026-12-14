import { createFileRoute } from "@tanstack/react-router";
import { ServerEdgeView } from "@/views/shell/servers/id/settings/edge/view";

export const Route = createFileRoute("/_shell/servers/$id/settings/edge")({
  staticData: { title: "Edge · Server settings · Meridian" },
  component: ServerEdgeView
});
