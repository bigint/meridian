import { createFileRoute } from "@tanstack/react-router";
import { ServiceMetricsView } from "@/views/shell/services/id/metrics/view";

export const Route = createFileRoute("/_shell/services/$id/metrics")({
  staticData: { title: "Metrics · Service · Meridian" },
  component: ServiceMetricsView
});
