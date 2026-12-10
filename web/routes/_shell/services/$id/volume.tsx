import { createFileRoute } from "@tanstack/react-router";
import { ServiceVolumeView } from "@/views/shell/services/id/volume/view";

export const Route = createFileRoute("/_shell/services/$id/volume")({
  staticData: { title: "Volume · Service · Meridian" },
  component: ServiceVolumeView
});
