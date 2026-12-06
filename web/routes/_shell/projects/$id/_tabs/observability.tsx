import { createFileRoute } from "@tanstack/react-router";
import { ObservabilityView } from "@/views/shell/projects/id/tabs/observability/view";

export const Route = createFileRoute(
  "/_shell/projects/$id/_tabs/observability"
)({
  staticData: { title: "Observability · Project · Meridian" },
  component: ObservabilityView
});
