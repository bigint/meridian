import { createFileRoute } from "@tanstack/react-router";
import { DeploymentView } from "@/views/shell/deployments/id/view";

export const Route = createFileRoute("/_shell/deployments/$id")({
  staticData: { title: "Deployment · Meridian" },
  component: DeploymentView
});
