import { createFileRoute } from "@tanstack/react-router";
import { ServiceVariablesView } from "@/views/shell/services/id/variables/view";

export const Route = createFileRoute("/_shell/services/$id/variables")({
  staticData: { title: "Variables · Service · Meridian" },
  component: ServiceVariablesView
});
