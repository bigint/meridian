import { createFileRoute } from "@tanstack/react-router";
import { ServiceView } from "@/views/shell/services/id/view";

export const Route = createFileRoute("/_shell/services/$id/")({
  staticData: { title: "Service · Meridian" },
  component: ServiceView
});
