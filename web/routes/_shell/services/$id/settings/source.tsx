import { createFileRoute } from "@tanstack/react-router";
import { ServiceSourceView } from "@/views/shell/services/id/settings/source/view";

export const Route = createFileRoute("/_shell/services/$id/settings/source")({
  staticData: { title: "Source · Service settings · Meridian" },
  component: ServiceSourceView
});
