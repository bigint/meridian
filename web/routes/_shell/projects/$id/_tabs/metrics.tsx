import { createFileRoute } from "@tanstack/react-router";
import { ProjectMetrics } from "@/components/projects/project-metrics";

export const Route = createFileRoute("/_shell/projects/$id/_tabs/metrics")({
  staticData: { title: "Metrics · Project · Meridian" },
  component: ProjectMetrics
});
