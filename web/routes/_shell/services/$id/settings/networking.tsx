import { createFileRoute } from "@tanstack/react-router";
import { ServiceNetworkingView } from "@/views/shell/services/id/settings/networking/view";

export const Route = createFileRoute(
  "/_shell/services/$id/settings/networking"
)({
  staticData: { title: "Networking · Service settings · Meridian" },
  component: ServiceNetworkingView
});
