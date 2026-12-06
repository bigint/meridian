import { createFileRoute } from "@tanstack/react-router";
import { ServiceLogsView } from "@/views/shell/services/id/logs/view";

export const Route = createFileRoute("/_shell/services/$id/logs")({
  staticData: { title: "Logs · Service · Meridian" },
  component: ServiceLogsView
});
