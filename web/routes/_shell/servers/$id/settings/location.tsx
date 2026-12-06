import { createFileRoute } from "@tanstack/react-router";
import { ServerLocationView } from "@/views/shell/servers/id/settings/location/view";

export const Route = createFileRoute("/_shell/servers/$id/settings/location")({
  staticData: { title: "Location · Server settings · Meridian" },
  component: ServerLocationView
});
