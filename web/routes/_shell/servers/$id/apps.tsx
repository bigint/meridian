import { createFileRoute } from "@tanstack/react-router";
import { ServerAppsView } from "@/views/shell/servers/id/apps/view";

export const Route = createFileRoute("/_shell/servers/$id/apps")({
  staticData: { title: "Services · Server · Meridian" },
  component: ServerAppsView
});
