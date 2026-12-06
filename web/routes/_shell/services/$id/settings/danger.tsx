import { createFileRoute } from "@tanstack/react-router";
import { ServiceDangerView } from "@/views/shell/services/id/settings/danger/view";

export const Route = createFileRoute("/_shell/services/$id/settings/danger")({
  staticData: { title: "Danger zone · Service settings · Meridian" },
  component: ServiceDangerView
});
