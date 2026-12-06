import { createFileRoute } from "@tanstack/react-router";
import { ServiceDeployView } from "@/views/shell/services/id/settings/deploy/view";

export const Route = createFileRoute("/_shell/services/$id/settings/deploy")({
  staticData: { title: "Deploy · Service settings · Meridian" },
  component: ServiceDeployView
});
