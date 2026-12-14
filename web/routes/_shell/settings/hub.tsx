import { createFileRoute } from "@tanstack/react-router";
import { HubView } from "@/views/shell/settings/hub/view";

export const Route = createFileRoute("/_shell/settings/hub")({
  staticData: { title: "Location · Settings · Meridian" },
  component: HubView
});
