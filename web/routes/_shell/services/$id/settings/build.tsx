import { createFileRoute } from "@tanstack/react-router";
import { ServiceBuildView } from "@/views/shell/services/id/settings/build/view";

export const Route = createFileRoute("/_shell/services/$id/settings/build")({
  staticData: { title: "Build · Service settings · Meridian" },
  component: ServiceBuildView
});
