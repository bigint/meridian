import { createFileRoute } from "@tanstack/react-router";
import { DeploymentsView } from "@/views/shell/deployments/view";

export const Route = createFileRoute("/_shell/deployments/")({
  staticData: { title: "Deployments · Meridian" },
  component: DeploymentsView
});
