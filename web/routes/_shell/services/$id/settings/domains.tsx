import { createFileRoute } from "@tanstack/react-router";
import { ServiceDomainsView } from "@/views/shell/services/id/settings/domains/view";

export const Route = createFileRoute("/_shell/services/$id/settings/domains")({
  staticData: { title: "Domains · Service settings · Meridian" },
  component: ServiceDomainsView
});
